package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"
)

const (
	StatusDisconnected = "desconectado"
	StatusWaitingQR    = "aguardando_qr"
	StatusConnected    = "conectado"

	resubscribeEach = 10 * time.Minute
)

type App struct {
	store     *Store
	container *sqlstore.Container
	dedup     *Dedup

	mu     sync.RWMutex
	cli    *whatsmeow.Client
	status string
	qr     string
}

func main() {
	dataDir := getenv("DATA_DIR", "./data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	dsn := fmt.Sprintf("file:%s/whatsmeow.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)", dataDir)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	ctx := context.Background()
	container := sqlstore.NewWithDB(db, "sqlite3", waLog.Stdout("DB", "WARN", true))
	if err := container.Upgrade(ctx); err != nil {
		log.Fatalf("upgrade db: %v", err)
	}
	st, err := NewStore(db)
	if err != nil {
		log.Fatalf("config store: %v", err)
	}
	app := &App{store: st, container: container, dedup: NewDedup(DedupWindow), status: StatusDisconnected}
	if err := app.startClient(ctx, false); err != nil {
		log.Fatalf("whatsapp: %v", err)
	}
	go app.resubscribeLoop()

	srv := &http.Server{Addr: getenv("LISTEN_ADDR", ":8080"), Handler: app.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("[web] interface em %s", srv.Addr)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatalf("http: %v", err)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("[main] encerrando")
	_ = srv.Shutdown(ctx)
	if cli := app.client(); cli != nil {
		cli.Disconnect()
	}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (a *App) client() *whatsmeow.Client {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cli
}

func (a *App) setState(status, qr string) {
	a.mu.Lock()
	a.status, a.qr = status, qr
	a.mu.Unlock()
}

// startClient builds a client (fresh device if fresh=true) and connects; shows QR if unpaired.
func (a *App) startClient(ctx context.Context, fresh bool) error {
	device, err := a.device(ctx, fresh)
	if err != nil {
		return err
	}
	cli := whatsmeow.NewClient(device, waLog.Stdout("WA", "INFO", true))
	cli.EnableAutoReconnect = true // backs off on its own; no aggressive loop
	cli.AddEventHandler(a.handleEvent)
	a.mu.Lock()
	a.cli = cli
	a.mu.Unlock()

	if cli.Store.ID == nil {
		qrCh, err := cli.GetQRChannel(ctx)
		if err != nil {
			return err
		}
		go a.watchQR(qrCh)
	}
	if err := cli.Connect(); err != nil {
		a.setState(StatusDisconnected, "")
		return err
	}
	return nil
}

func (a *App) device(ctx context.Context, fresh bool) (*store.Device, error) {
	if fresh {
		return a.container.NewDevice(), nil
	}
	return a.container.GetFirstDevice(ctx)
}

func (a *App) watchQR(ch <-chan whatsmeow.QRChannelItem) {
	for item := range ch {
		if item.Event == whatsmeow.QRChannelEventCode {
			log.Println("[qr] novo QR code emitido")
			a.setState(StatusWaitingQR, item.Code)
			continue
		}
		log.Printf("[qr] evento: %s", item.Event)
	}
}

func (a *App) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *events.Connected:
		log.Println("[wa] conectado")
		a.setState(StatusConnected, "")
		go a.subscribeNewsletters()
	case *events.Disconnected:
		log.Println("[wa] desconectado; reconexão automática ativa")
		a.setState(StatusDisconnected, "")
	case *events.LoggedOut:
		log.Printf("[wa] sessão encerrada (%v); gerando novo QR", evt.Reason)
		go a.resetSession(context.Background())
	case *events.Message:
		a.handleMessage(evt)
	}
}

func (a *App) handleMessage(evt *events.Message) {
	if evt.Info.IsFromMe {
		return
	}
	chat := evt.Info.Chat.String()
	name, monitored := a.store.ChatName(chat)
	if !monitored {
		return
	}
	text := ExtractText(evt.Message)
	if text == "" {
		return
	}
	word, ok := MatchKeyword(text, a.store.Keywords())
	if !ok {
		return
	}
	if a.dedup.Seen(chat, text) {
		log.Printf("[alerta] duplicado ignorado (%s)", chat)
		return
	}
	if name == "" {
		name = chat
	}
	log.Printf("[alerta] match %q em %s", word, name)
	body := fmt.Sprintf("🔔 *Alerta*\n*Origem:* %s\n*Palavra:* %s\n\n%s", name, word, Truncate(text, MaxSnippetLen))
	if err := a.sendToTarget(body); err != nil {
		log.Printf("[alerta] erro ao enviar: %v", err)
	}
}

// targetJIDs are the configured recipients, or the user's own chat when the list is empty.
func (a *App) targetJIDs() ([]types.JID, error) {
	targets, err := a.store.Targets()
	if err != nil {
		return nil, err
	}
	var out []types.JID
	for _, t := range targets {
		if jid, err := types.ParseJID(t.JID); err == nil {
			out = append(out, jid)
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	cli := a.client()
	if cli == nil || cli.Store.ID == nil {
		return nil, fmt.Errorf("sem destinatários e sem sessão")
	}
	return []types.JID{cli.Store.ID.ToNonAD()}, nil
}

// ParseTarget accepts a bare phone number (digits, optional +) or a full JID.
func ParseTarget(raw string) (types.JID, error) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "@") {
		return types.ParseJID(raw)
	}
	digits := strings.TrimPrefix(raw, "+")
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return types.JID{}, fmt.Errorf("número inválido: use apenas dígitos com DDI, ex. 5511999999999")
	}
	return types.NewJID(digits, types.DefaultUserServer), nil
}

// sendToTarget sends to every recipient; one failing recipient doesn't block the others.
func (a *App) sendToTarget(text string) error {
	cli := a.client()
	if cli == nil || !cli.IsConnected() {
		return fmt.Errorf("whatsapp desconectado")
	}
	targets, err := a.targetJIDs()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var errs []error
	for _, to := range targets {
		if _, err := cli.SendMessage(ctx, to, &waE2E.Message{Conversation: proto.String(text)}); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", to, err))
		}
	}
	return errors.Join(errs...)
}

func (a *App) resetSession(ctx context.Context) {
	if cli := a.client(); cli != nil {
		if cli.Store.ID != nil {
			if err := cli.Logout(ctx); err != nil {
				log.Printf("[wa] logout: %v", err) // session may already be dead server-side
			}
		}
		cli.Disconnect()
	}
	a.setState(StatusDisconnected, "")
	if err := a.startClient(ctx, true); err != nil {
		log.Printf("[wa] erro ao reiniciar sessão: %v", err)
	}
}

func (a *App) subscribeNewsletters() {
	cli := a.client()
	if cli == nil {
		return
	}
	for jidStr := range a.store.MonitoredSet() {
		jid, err := types.ParseJID(jidStr)
		if err != nil || jid.Server != types.NewsletterServer {
			continue
		}
		if _, err := cli.NewsletterSubscribeLiveUpdates(context.Background(), jid); err != nil {
			log.Printf("[canal] subscribe %s: %v", jidStr, err)
		}
	}
}

// ponytail: fixed re-subscribe interval; read the TTL returned by NewsletterSubscribeLiveUpdates if channels go stale.
func (a *App) resubscribeLoop() {
	for range time.Tick(resubscribeEach) {
		if cli := a.client(); cli != nil && cli.IsConnected() {
			a.subscribeNewsletters()
		}
	}
}
