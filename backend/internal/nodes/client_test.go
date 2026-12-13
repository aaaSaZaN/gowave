package nodes

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"gowave/internal/database"

	"github.com/klauspost/compress/zstd"
)

// A program on NODE_PORT that is not this panel's node used to surface only
// as "certificate signed by unknown authority".
func TestCheckHealthExplainsForeignCertificate(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "panel-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewNodeClient(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	stranger := httptest.NewTLSServer(http.NotFoundHandler())
	defer stranger.Close()
	host, portText, _ := net.SplitHostPort(stranger.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)

	result, err := client.CheckHealth(&database.Node{Address: host, Port: &port})
	if err == nil || result.IsAlive {
		t.Fatalf("health check against a foreign certificate succeeded: %+v", result)
	}
	if !strings.Contains(result.StatusMsg, "unknown authority") || !strings.Contains(result.StatusMsg, "not a node of this panel") {
		t.Fatalf("StatusMsg = %q", result.StatusMsg)
	}
}

func TestNodeRequestsIdentifyGowave(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Better-One"); got != "true" {
			t.Errorf("X-Better-One = %q, want true", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client := testNodeClient(t, server)
	host, portText, _ := net.SplitHostPort(server.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	node := &database.Node{Address: host, Port: &port}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			var body interface{}
			if method == http.MethodPost {
				body = map[string]string{"test": "request"}
			}
			response, err := client.doRequest(t.Context(), node, method, "/node/test", body)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				t.Fatalf("status = %d, want 204", response.StatusCode)
			}
		})
	}
}

func TestGeocheckUsesDedicatedClientAndLargerBodyLimit(t *testing.T) {
	report := strings.Repeat("x", 8<<20)
	body := `{"response":{"report":"` + report + `"}}`
	transport := func(expectedPath string) *http.Client {
		return &http.Client{Transport: nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != expectedPath {
				t.Fatalf("client for %s received %s", expectedPath, r.URL.Path)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
	}
	const otherPath = "/node/test"
	client := &Client{httpClient: transport(otherPath), geocheckHTTPClient: transport(GeocheckPath)}
	node := &database.Node{Address: "example.com"}
	if result, err := client.Call(t.Context(), node, GeocheckPath, nil); err != nil || result["report"] != report {
		t.Fatalf("could not read GeoCheck report: %v", err)
	}
	if _, err := client.Call(t.Context(), node, otherPath, nil); err == nil {
		t.Fatal("ordinary node call accepted a GeoCheck-sized response")
	}
}

func decodeNodeRequest(r *http.Request, target interface{}) error {
	if r.Header.Get("Content-Encoding") == "zstd" {
		reader, err := zstd.NewReader(r.Body)
		if err != nil {
			return err
		}
		defer reader.Close()
		return json.NewDecoder(reader).Decode(target)
	}
	return json.NewDecoder(r.Body).Decode(target)
}

func TestStartXrayUsesCompressedDedicatedClientAndLegacyFallback(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	client := testNodeClient(t, server)
	if deadline := client.startHTTPClient.Transport.(*http.Transport).ResponseHeaderTimeout; deadline < 60*time.Second {
		t.Fatalf("response header timeout = %s, want at least a minute", deadline)
	}
	if client.startHTTPClient.Timeout < 60*time.Second || client.httpClient.Timeout != 30*time.Second {
		t.Fatalf("unexpected start and ordinary timeouts: %s, %s", client.startHTTPClient.Timeout, client.httpClient.Timeout)
	}
	data := strings.Repeat("client-config", 1000)
	var encodings []string
	client.startHTTPClient.Transport = nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
		encoding := r.Header.Get("Content-Encoding")
		encodings = append(encodings, encoding)
		if r.URL.Path != startXrayPath || r.Method != http.MethodPost {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var got map[string]string
		if err := decodeNodeRequest(r, &got); err != nil || got["config"] != data {
			t.Fatalf("invalid start payload: %v", err)
		}
		if encoding == "zstd" {
			if r.ContentLength >= int64(len(data)) {
				t.Fatalf("payload did not compress: %d bytes", r.ContentLength)
			}
			return &http.Response{StatusCode: http.StatusUnsupportedMediaType, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"response":{"isStarted":true}}`))}, nil
	})
	if ok, err := client.StartXray(&database.Node{Address: "example.com"}, map[string]interface{}{"config": data}); err != nil || !ok {
		t.Fatalf("start after fallback: ok=%v, err=%v", ok, err)
	}
	if len(encodings) != 2 || encodings[0] != "zstd" || encodings[1] != "" {
		t.Fatalf("unexpected request encodings: %v", encodings)
	}
}

type cancelOnReadBody struct {
	cancel context.CancelFunc
}

func (b cancelOnReadBody) Read([]byte) (int, error) {
	b.cancel()
	return 0, context.Canceled
}

func (cancelOnReadBody) Close() error { return nil }

func TestStartXrayReturnsErrorWhenContextCanceledDuringBodyRead(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	client := testNodeClient(t, server)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.startHTTPClient.Transport = nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       cancelOnReadBody{cancel: cancel},
		}, nil
	})
	ok, err := client.startXray(ctx, &database.Node{Address: "example.com"}, map[string]interface{}{})
	if ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("startXray = (%v, %v), want (false, context.Canceled)", ok, err)
	}
}

func testNodeClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := NewNodeClient(ca, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNodeClientRequiresTrustedCA(t *testing.T) {
	for _, ca := range [][]byte{nil, []byte("invalid")} {
		if _, err := NewNodeClient(ca, nil, nil, nil, nil); err == nil {
			t.Fatal("accepted missing or invalid CA")
		}
	}
}

func TestNodeRequestDestinations(t *testing.T) {
	client := &Client{httpClient: &http.Client{Transport: nodeRoundTrip(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request to %s", r.URL)
		return nil, nil
	})}}
	for _, host := range []string{"", "node@other", "node/path", "node?x", "node#x", "node:443", "https://node", "fe80::1%eth0", "169.254.169.254", "::ffff:169.254.169.254", "0.0.0.0", "::", "ff02::1"} {
		if _, err := client.CheckHealth(&database.Node{Address: host}); err == nil {
			t.Errorf("accepted host %q", host)
		}
	}
	for _, path := range []string{"/other", "/node/../other", "/node/%2e%2e/other", "/node//other"} {
		if _, err := client.Call(t.Context(), &database.Node{Address: "node"}, path, nil); err == nil {
			t.Errorf("accepted path %q", path)
		}
	}
	for _, host := range []string{"2001:db8::1", "[2001:db8::1]"} {
		if got, err := nodeAuthority(&database.Node{Address: host}); err != nil || got != "[2001:db8::1]:443" {
			t.Errorf("%s: got %q, %v", host, got, err)
		}
	}
}

func TestNodeRedirectAndQueryIsolation(t *testing.T) {
	const repo = "org/repo&extra=value#fragment"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/node/updates/check" || r.URL.Query().Get("repo") != repo || len(r.URL.Query()) != 1 {
			t.Errorf("unexpected request %s", r.URL)
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := testNodeClient(t, server)
	host, portText, _ := net.SplitHostPort(server.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	if _, err := client.CheckUpdates(&database.Node{Address: host, Port: &port}, repo); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("expected redirect rejection, got %v", err)
	}
}
