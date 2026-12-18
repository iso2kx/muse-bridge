// muse-bridge: a local HTTP API for Meta Muse over WhatsApp, as a linked device on your own number.
//
// whatsmeow wraps prompts to Muse in WASA encryption (encryptWASAMessage), which Muse requires.
// It also decrypts Muse's msmsg replies. Baileys did neither when this was written.
//
// It listens on localhost only and only ever sends to Muse's chat. It never stores another chat's content.
//
//	GET  /health               {connected, museJid, qrPending, wasaReady}
//	GET  /qr                   live QR page, auto-refreshing (scan within ~20 s)
//	POST /send {text}          send without waiting
//	POST /ask  {text, timeout=600, settle=20}  send, then collect replies until `settle` s of quiet
//	GET  /history?n=20         last n Muse-chat messages
package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	_ "modernc.org/sqlite"
)

// addr is the HTTP listen address. Keep it on localhost: the API has no authentication.
var addr = cmp.Or(os.Getenv("MUSE_BRIDGE_ADDR"), "127.0.0.1:3917")

var (
	dir     = must(os.Getwd())
	logFile = filepath.Join(dir, "muse-chat.jsonl")
	cli     *whatsmeow.Client

	mu      sync.Mutex
	qrCode  string         // current QR payload while unpaired
	waiters []chan chatRec // open /ask calls
	asking  bool           // one /ask at a time, so replies can't cross
)

type chatRec struct {
	ID     string `json:"id"`
	FromMe bool   `json:"fromMe"`
	Ts     int64  `json:"ts"`
	Text   string `json:"text"`
	File   string `json:"file,omitempty"` // absolute path of an attachment Muse sent, saved under files/
}

// safeName keeps a sent file name usable on Windows and inside files/ (no path tricks).
func safeName(id, name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = name[strings.LastIndex(name, "/")+1:] // not filepath.Base: on Windows it also eats "a:" as a drive
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "file"
	}
	return id + "-" + name
}

// mediaOf returns the attachment in a message with a file name and its caption, or nil when there is none.
func mediaOf(m *waE2E.Message) (whatsmeow.DownloadableMessage, string, string) {
	switch {
	case m.GetDocumentMessage() != nil:
		d := m.GetDocumentMessage()
		return d, d.GetFileName(), d.GetCaption()
	case m.GetImageMessage() != nil:
		d := m.GetImageMessage()
		return d, mediaName("image", d.GetMimetype()), d.GetCaption()
	case m.GetVideoMessage() != nil:
		d := m.GetVideoMessage()
		return d, mediaName("video", d.GetMimetype()), d.GetCaption()
	case m.GetAudioMessage() != nil:
		d := m.GetAudioMessage()
		return d, mediaName("audio", d.GetMimetype()), ""
	case m.GetStickerMessage() != nil:
		d := m.GetStickerMessage()
		return d, mediaName("sticker", d.GetMimetype()), ""
	}
	return nil, "", ""
}

// mediaName names an attachment that has no file name: "image/jpeg" -> "image.jpeg", "audio/ogg; codecs=opus" -> "audio.ogg".
// ponytail: the extension is the MIME subtype, so video/quicktime saves as .quicktime; map subtypes if a viewer needs it.
func mediaName(kind, mimetype string) string {
	if ext := strings.TrimSpace(strings.SplitN(mimetype[strings.Index(mimetype, "/")+1:], ";", 2)[0]); ext != "" {
		return kind + "." + ext
	}
	return kind
}

// saveMedia downloads an attachment Muse sent and returns (path, text for the transcript).
func saveMedia(d whatsmeow.DownloadableMessage, name, caption, id string) (string, string) {
	data, err := cli.Download(context.Background(), d)
	if err != nil {
		return "", "[file " + name + " failed to download: " + err.Error() + "]"
	}
	os.MkdirAll(filepath.Join(dir, "files"), 0o700)
	p := filepath.Join(dir, "files", safeName(id, name))
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", "[file " + name + " failed to save: " + err.Error() + "]"
	}
	return p, strings.TrimSpace("[file] " + p + "\n" + caption)
}

// fieldNames lists which fields a message carries. Names only, never content.
func fieldNames(m *waE2E.Message) (fields []string) {
	m.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		fields = append(fields, string(fd.Name()))
		return true
	})
	return
}

// tail returns the last n messages of a JSONL file, one per ID (a streamed answer's final edit
// replaces its first version in place). An absent file is an empty history.
func tail(file string, n int) []chatRec {
	b, _ := os.ReadFile(file)
	out := []chatRec{}
	at := map[string]int{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r chatRec
		if json.Unmarshal([]byte(l), &r) != nil {
			continue
		}
		if i, ok := at[r.ID]; ok {
			out[i] = r
			continue
		}
		at[r.ID] = len(out)
		out = append(out, r)
	}
	return out[max(0, len(out)-n):]
}

func logRec(rec chatRec) {
	if f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_ = json.NewEncoder(f).Encode(rec)
		f.Close()
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func main() {
	ctx := context.Background()
	store.DeviceProps.Os = proto.String("muse-bridge")
	log := waLog.Stdout("wa", "INFO", false)
	db := must(sqlstore.New(ctx, "sqlite", "file:"+filepath.Join(dir, "wa.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", log))
	cli = whatsmeow.NewClient(must(db.GetFirstDevice(ctx)), log)
	cli.AddEventHandler(onEvent)

	go serveHTTP()
	// Unpaired: keep QR rounds coming (each round times out after ~2.5 min) until a scan succeeds.
	for cli.Store.ID == nil {
		qr := must(cli.GetQRChannel(ctx))
		if err := cli.Connect(); err != nil {
			panic(err)
		}
		ev := ""
		for it := range qr {
			mu.Lock()
			qrCode = ""
			if it.Event == "code" {
				qrCode = it.Code
			} else {
				ev = it.Event
				log.Infof("pairing: %s %v", it.Event, it.Error)
			}
			mu.Unlock()
		}
		if ev == "success" {
			break
		}
		cli.Disconnect()
		time.Sleep(2 * time.Second)
	}
	if !cli.IsConnected() {
		if err := cli.Connect(); err != nil {
			panic(err)
		}
	}
	log.Infof("http on %s", addr)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	<-sig
	cli.Disconnect()
}

// textOf returns the visible text of a (possibly streamed or edited) message.
func textOf(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	if t := m.GetConversation(); t != "" {
		return t
	}
	if t := m.GetExtendedTextMessage().GetText(); t != "" {
		return t
	}
	if pm := m.GetProtocolMessage(); pm != nil && pm.GetEditedMessage() != nil {
		return textOf(pm.GetEditedMessage())
	}
	// Muse/Meta AI answers arrive as AIRichResponseMessage: text lives in submessages, or in the
	// unifiedResponse JSON blob (newer clients). ponytail: only text parts; tables/code/images are skipped.
	if rr := m.GetRichResponseMessage(); rr != nil {
		var parts []string
		for _, sm := range rr.GetSubmessages() {
			if t := sm.GetMessageText(); t != "" {
				parts = append(parts, t)
			}
		}
		if len(parts) == 0 {
			parts = jsonStrings(rr.GetUnifiedResponse().GetData(), "text")
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// jsonStrings collects every string value stored under `key` anywhere in a JSON document.
func jsonStrings(data []byte, key string) (out []string) {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if s, ok := c.(string); ok && k == key && s != "" {
					out = append(out, s)
				} else {
					walk(c)
				}
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(v)
	return out
}

func onEvent(evt any) {
	m, ok := evt.(*events.Message)
	if !ok || m.Info.Chat.ToNonAD() != types.MuseJID {
		return // never keep other chats' content
	}
	m = m.UnwrapRaw() // documentWithCaption/ephemeral wrappers hide the attachment otherwise
	rec := chatRec{ID: m.Info.ID, FromMe: m.Info.IsFromMe, Ts: m.Info.Timestamp.UnixMilli(), Text: textOf(m.Message)}
	if d, name, caption := mediaOf(m.Message); d != nil && !rec.FromMe {
		rec.File, rec.Text = saveMedia(d, name, caption, m.Info.ID)
	}
	// Streamed answers end with a MESSAGE_EDIT of the first message: file it under that message's ID.
	if pm := m.Message.GetProtocolMessage(); pm.GetType() == waE2E.ProtocolMessage_MESSAGE_EDIT && pm.GetKey().GetID() != "" {
		rec.ID = pm.GetKey().GetID()
	}
	if os.Getenv("MUSE_DEBUG") != "" { // metadata only: which message fields arrived, never their content
		pm := m.Message.GetProtocolMessage()
		fmt.Printf("[muse-debug] id=%s fromMe=%v edit=%q text=%v fields=%v pmType=%v pmKey=%s rr=%v\n", rec.ID, rec.FromMe, m.Info.Edit, rec.Text != "", fieldNames(m.Message),
			pm.GetType(), pm.GetKey().GetID(), m.Message.GetRichResponseMessage().GetMessageType())
	}
	if rec.Text == "" { // receipts, reactions, typing and so on: not part of the transcript
		// Leave a trace (field names only) of anything else, so a message type this bridge cannot read is not lost without a sign.
		if !rec.FromMe && m.Message.GetProtocolMessage() == nil && m.Message.GetReactionMessage() == nil {
			fmt.Printf("[muse-drop] id=%s fields=%v\n", rec.ID, fieldNames(m.Message))
		}
		return
	}
	logRec(rec)
	if !rec.FromMe {
		mu.Lock()
		for _, w := range waiters {
			select {
			case w <- rec:
			default:
			}
		}
		mu.Unlock()
	}
}

func send(ctx context.Context, text string) (string, error) {
	if !cli.IsConnected() || cli.Store.ID == nil {
		return "", errors.New("not connected")
	}
	r, err := cli.SendMessage(ctx, types.MuseJID, &waE2E.Message{Conversation: proto.String(text)})
	if err == nil { // our own sends don't come back as events, so record them here
		logRec(chatRec{ID: r.ID, FromMe: true, Ts: r.Timestamp.UnixMilli(), Text: text})
	}
	return r.ID, err
}

func ask(ctx context.Context, text string, timeout, settle time.Duration) (any, error) {
	mu.Lock()
	if asking {
		mu.Unlock()
		return nil, errors.New("busy: another /ask is in flight")
	}
	asking = true
	w := make(chan chatRec, 64)
	waiters = append(waiters, w)
	mu.Unlock()
	defer func() {
		mu.Lock()
		asking = false
		for i, x := range waiters {
			if x == w {
				waiters = append(waiters[:i], waiters[i+1:]...)
				break
			}
		}
		mu.Unlock()
	}()

	id, err := send(ctx, text)
	if err != nil {
		return nil, err
	}
	// Muse streams long answers as edits of one message, so keep the latest text per message ID.
	var order []string
	latest := map[string]chatRec{}
	deadline := time.After(timeout)
	var quiet <-chan time.Time
	for {
		select {
		case r := <-w:
			if _, seen := latest[r.ID]; !seen {
				order = append(order, r.ID)
			}
			latest[r.ID] = r
			quiet = time.After(settle)
		case <-quiet:
			return result(id, order, latest, false), nil
		case <-deadline:
			return result(id, order, latest, true), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func result(id string, order []string, latest map[string]chatRec, timedOut bool) any {
	replies := make([]chatRec, 0, len(order))
	for _, k := range order {
		replies = append(replies, latest[k])
	}
	return map[string]any{"sentId": id, "replies": replies, "timedOut": timedOut}
}

func serveHTTP() {
	j := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	body := func(r *http.Request) (b struct {
		Text    string  `json:"text"`
		Timeout float64 `json:"timeout"`
		Settle  float64 `json:"settle"`
	}, err error) {
		err = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&b)
		if err == nil && b.Text == "" {
			err = errors.New("text required")
		}
		return
	}
	http.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		qr := qrCode != ""
		mu.Unlock()
		// wasaReady: the WASA root secret for Muse has arrived via app-state sync; prompts can't be sent before then.
		// The store's sub-stores are nil until the device is paired.
		paired := cli.Store.ID != nil
		root := ""
		if paired {
			root, _ = cli.Store.ChatSettings.GetWASARootSecretID(r.Context(), types.MuseJID)
		}
		j(w, 200, map[string]any{"connected": cli.IsConnected() && paired, "museJid": types.MuseJID.String(),
			"qrPending": qr, "wasaReady": root != ""})
	})
	http.HandleFunc("GET /qr", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		code := qrCode
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if code == "" {
			fmt.Fprint(w, `<meta http-equiv="refresh" content="3"><p>No QR pending (already linked, or waiting for the next code).</p>`)
			return
		}
		png, _ := qrcode.Encode(code, qrcode.Medium, 320)
		fmt.Fprintf(w, `<meta http-equiv="refresh" content="5"><h3>WhatsApp &rarr; Linked devices &rarr; Link a device</h3>
<img src="data:image/png;base64,%s" alt="QR">`, base64.StdEncoding.EncodeToString(png))
	})
	http.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		b, err := body(r)
		if err != nil {
			j(w, 400, map[string]string{"error": err.Error()})
			return
		}
		id, err := send(r.Context(), b.Text)
		if err != nil {
			j(w, 503, map[string]string{"error": err.Error()})
			return
		}
		j(w, 200, map[string]string{"id": id})
	})
	http.HandleFunc("POST /ask", func(w http.ResponseWriter, r *http.Request) {
		b, err := body(r)
		if err != nil {
			j(w, 400, map[string]string{"error": err.Error()})
			return
		}
		sec := func(v, def float64) time.Duration {
			if v <= 0 {
				v = def
			}
			return time.Duration(v * float64(time.Second))
		}
		res, err := ask(r.Context(), b.Text, sec(b.Timeout, 600), sec(b.Settle, 20))
		if err != nil {
			j(w, 503, map[string]string{"error": err.Error()})
			return
		}
		j(w, 200, res)
	})
	http.HandleFunc("GET /history", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 {
			n = 20
		}
		j(w, 200, tail(logFile, n))
	})
	panic(http.ListenAndServe(addr, nil))
}
