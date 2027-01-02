package nodessh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/ssh"

	"gowave/internal/database"
	"gowave/internal/middleware"
	"gowave/internal/testdb"
)

func asAdmin(r *http.Request, id string) *http.Request {
	claims := &middleware.TokenClaims{Role: "ADMIN", UUID: id}
	return r.WithContext(context.WithValue(r.Context(), middleware.AdminContextKey, claims))
}

func TestVaultAttemptLimitPerAdmin(t *testing.T) {
	h := NewHandler(testdb.Open(t), "compatibility-test-secret-at-least-32-characters")
	const body = `{"blinded":"4vKuCmq8TnGohKlhxQBRX1jjC2qlgt2NtqZZReCNLXY="}`
	check := func(id, data string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader(data))
		if id != "" {
			r = asAdmin(r, id)
		}
		w := httptest.NewRecorder()
		h.EvaluateVault(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
		}
		if want == 200 && !strings.Contains(w.Body.String(), "/FdUoNwpTDUedJiFjkjZl+8DJZBlL+imXghqsb5HzlQ=") {
			t.Fatal("unexpected evaluation")
		}
	}
	check("", body, 403)
	check("one", "{", 400)
	check("one", `{"blinded":"YQ=="}`, 400)
	for range 10 {
		check("one", body, 200)
	}
	check("one", body, 429)
	check("two", body, 200)
}

func ticketServer(t *testing.T) (*httptest.Server, func() string) {
	t.Helper()
	db := testdb.Open(t)
	if err := db.Create(&database.Node{UUID: "local", Name: "local", Address: "127.0.0.1"}).Error; err != nil {
		t.Fatal(err)
	}
	h := NewHandler(db, "test", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer test" {
				http.Error(w, "invalid token", 401)
				return
			}
			next.ServeHTTP(w, asAdmin(r, "admin"))
		})
	})
	router := chi.NewRouter()
	router.Post("/ticket/{uuid}", h.Ticket)
	router.Get("/socket", h.Socket)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	issue := func() string {
		t.Helper()
		r := httptest.NewRequest("POST", "/ticket/local", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, asAdmin(r, "admin"))
		var result struct {
			Response struct {
				Ticket           string
				ExpiresInSeconds int
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Response.Ticket == "" || result.Response.ExpiresInSeconds != 15 {
			t.Fatalf("ticket response: %s", w.Body)
		}
		return result.Response.Ticket
	}
	return srv, issue
}

func TestSessionTicketBoundToClientAndConsumed(t *testing.T) {
	srv, issue := ticketServer(t)
	ticket := issue()
	for _, tc := range []struct {
		ip, protocol string
		status       int
		message      string
	}{
		{"127.0.0.1", "", 401, "invalid credentials"},
		{"192.0.2.1", "rw, " + ticket + ", test", 401, "ticket mismatch"},
		{"127.0.0.1", "rw, " + ticket + ", test", 401, "invalid ticket"},
	} {
		r := httptest.NewRequest("GET", "/socket", nil)
		r.RemoteAddr = net.JoinHostPort(tc.ip, "1212")
		r.Header.Set("Sec-WebSocket-Protocol", tc.protocol)
		w := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
}

func dialTerminal(t *testing.T, ctx context.Context, srv *httptest.Server, ticket string) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.Dial(ctx, srv.URL+"/socket", &websocket.DialOptions{Subprotocols: []string{"rw", ticket, "test"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return ws
}

func TestTerminalRefusesInvalidControls(t *testing.T) {
	srv, issue := ticketServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, tc := range []struct{ data, message string }{
		{"{", "Malformed control message"},
		{`{"t":"unknown"}`, "Unknown control message"},
		{`{"t":"open","host":"127.0.0.1","username":"user","port":22,"rows":24,"cols":1001}`, "Invalid SSH open request"},
		{`{"t":"open","host":"example.org","username":"user","port":22,"rows":24,"cols":80}`, "Host does not belong to this node"},
	} {
		ws := dialTerminal(t, ctx, srv, issue())
		if err := ws.Write(ctx, websocket.MessageText, []byte(tc.data)); err != nil {
			t.Fatal(err)
		}
		var result control
		if err := wsjson.Read(ctx, ws, &result); err != nil || result.Type != "error" || result.Message != tc.message {
			t.Fatalf("%q: %+v, %v", tc.data, result, err)
		}
		ws.CloseNow()
	}
}

// A single loopback session echoes one line and reports a nonzero exit code.
func echoSession(listener net.Listener, config *ssh.ServerConfig) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return err
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	channel, ok := <-channels
	if !ok || channel.ChannelType() != "session" {
		return fmt.Errorf("missing session")
	}
	ch, reqs, err := channel.Accept()
	if err != nil {
		return err
	}
	defer ch.Close()
	for _, kind := range []string{"pty-req", "shell", "window-change"} {
		req, ok := <-reqs
		if !ok || req.Type != kind {
			return fmt.Errorf("expected %s", kind)
		}
		if err := req.Reply(true, nil); err != nil {
			return err
		}
	}
	if _, err := io.CopyN(ch, ch, 5); err != nil {
		return err
	}
	_, err = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{7}))
	return err
}

func TestTerminalSession(t *testing.T) {
	srv, issue := ticketServer(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	key := func() ssh.Signer {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			t.Fatal(err)
		}
		return signer
	}
	host, user := key(), key()
	config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if meta.User() != "tester" || ssh.FingerprintSHA256(k) != ssh.FingerprintSHA256(user.PublicKey()) {
			return nil, fmt.Errorf("unexpected client")
		}
		return nil, nil
	}}
	config.AddHostKey(host)
	done := make(chan error, 1)
	go func() { done <- echoSession(listener, config) }()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ws := dialTerminal(t, ctx, srv, issue())
	send := func(msg control) {
		t.Helper()
		if err := wsjson.Write(ctx, ws, msg); err != nil {
			t.Fatal(err)
		}
	}
	type message struct {
		ID          uint64
		Type        string `json:"t"`
		Data        []byte
		Fingerprint string
		Code        int
	}
	read := func(kind string) message {
		t.Helper()
		var msg message
		if err := wsjson.Read(ctx, ws, &msg); err != nil || msg.Type != kind {
			t.Fatalf("expected %s, got %s: %v", kind, msg.Type, err)
		}
		return msg
	}
	send(control{Type: "open", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "tester", Rows: 24, Cols: 80})
	challenge := read("hostkey")
	if challenge.Fingerprint != ssh.FingerprintSHA256(host.PublicKey()) {
		t.Fatal("wrong server fingerprint")
	}
	send(control{Type: "hostkey", ID: challenge.ID, Accept: true})
	send(control{Type: "identities", ID: read("agent-identities").ID, Keys: []string{string(ssh.MarshalAuthorizedKey(user.PublicKey()))}})
	request := read("agent-sign")
	sig, err := user.Sign(rand.Reader, request.Data)
	if err != nil {
		t.Fatal(err)
	}
	send(control{Type: "sign", ID: request.ID, Signature: base64.StdEncoding.EncodeToString(sig.Blob)})
	read("ready")
	send(control{Type: "resize", Rows: 40, Cols: 100})
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("echo\n")); err != nil {
		t.Fatal(err)
	}
	kind, data, err := ws.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || string(data) != "echo\n" {
		t.Fatalf("echo: %q, %v", data, err)
	}
	if code := read("exit").Code; code != 7 {
		t.Fatalf("exit status = %d", code)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
