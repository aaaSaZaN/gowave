package nodes

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gowave/internal/database"

	"github.com/golang-jwt/jwt/v5"
	"github.com/klauspost/compress/zstd"
)

const (
	startXrayPath           = "/node/xray/start"
	startXrayHeaderTimeout  = 75 * time.Second
	startXrayRequestTimeout = 85 * time.Second
)

type Client struct {
	httpClient         *http.Client
	startHTTPClient    *http.Client
	geocheckHTTPClient *http.Client
	rsaPrivKey         *rsa.PrivateKey
}

func nodeTLSWithCAVerification(caCertPEM, jwtPubKeyPEM []byte) (*tls.Config, error) {
	certPool := x509.NewCertPool()
	if !certPool.AppendCertsFromPEM(caCertPEM) {
		return nil, errors.New("missing or invalid node CA")
	}
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Node certificates have no DNS SAN. The derived SNI is for node
		// routing only. Verify server authentication against the panel CA on
		// every connection, including resumed sessions.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("no certificates presented by node")
			}
			opts := x509.VerifyOptions{Roots: certPool, Intermediates: x509.NewCertPool()}
			for _, cert := range state.PeerCertificates[1:] {
				opts.Intermediates.AddCert(cert)
			}
			_, err := state.PeerCertificates[0].Verify(opts)
			var unknownCA x509.UnknownAuthorityError
			if errors.As(err, &unknownCA) {
				return fmt.Errorf("%w: the service on this port is not a node of this panel; another program may hold NODE_PORT, or the node uses a SECRET_KEY from another panel", err)
			}
			return err
		},
	}
	if len(jwtPubKeyPEM) > 0 {
		tlsConfig.ServerName = DeriveSNI(string(caCertPEM), string(jwtPubKeyPEM))
	}
	return tlsConfig, nil
}

func NewNodeClient(caCertPEM, clientCertPEM, clientKeyPEM, jwtPrivKeyPEM, jwtPubKeyPEM []byte) (*Client, error) {
	tlsConfig, err := nodeTLSWithCAVerification(caCertPEM, jwtPubKeyPEM)
	if err != nil {
		return nil, err
	}
	if len(clientCertPEM) > 0 && len(clientKeyPEM) > 0 {
		cert, err := tls.X509KeyPair(clientCertPEM, clientKeyPEM)
		if err != nil {
			return nil, err
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	transport := &http.Transport{
		TLSClientConfig:       tlsConfig,
		DialContext:           dialNode,
		ResponseHeaderTimeout: 15 * time.Second,
	}
	startTransport := transport.Clone()
	startTransport.ResponseHeaderTimeout = startXrayHeaderTimeout
	geocheckTransport := transport.Clone()
	// A cold node can spend 30s fetching GeoCheck and 45s running it.
	geocheckTransport.ResponseHeaderTimeout = 80 * time.Second

	var rsaKey *rsa.PrivateKey
	if len(jwtPrivKeyPEM) > 0 {
		block, _ := pem.Decode(jwtPrivKeyPEM)
		if block != nil {
			if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
				if rk, ok := k.(*rsa.PrivateKey); ok {
					rsaKey = rk
				}
			} else if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
				rsaKey = k
			}
		}
	}

	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		httpClient: &http.Client{
			CheckRedirect: noRedirect,
			Transport:     transport,
			Timeout:       30 * time.Second,
		},
		startHTTPClient: &http.Client{
			CheckRedirect: noRedirect,
			Transport:     startTransport,
			Timeout:       startXrayRequestTimeout,
		},
		geocheckHTTPClient: &http.Client{
			CheckRedirect: noRedirect,
			Transport:     geocheckTransport,
			Timeout:       85 * time.Second,
		},
		rsaPrivKey: rsaKey,
	}, nil
}

func (c *Client) generateToken() (string, error) {
	if c.rsaPrivKey == nil {
		return "", nil
	}
	claims := jwt.MapClaims{
		"uuid":     nil,
		"username": nil,
		"role":     "API",
		"sub":      "remnawave",
		"iat":      time.Now().Unix(),
		"exp":      time.Now().Add(30 * 24 * time.Hour).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	return token.SignedString(c.rsaPrivKey)
}

// Check the resolved address at connect time, including after DNS changes.
// Private networks and explicitly configured loopback nodes are supported.
func dialNode(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	literal, _ := netip.ParseAddr(host)
	dialer := net.Dialer{Control: func(_, resolved string, _ syscall.RawConn) error {
		endpoint, err := netip.ParseAddrPort(resolved)
		if err != nil {
			return err
		}
		ip := endpoint.Addr().Unmap()
		if ip.IsGlobalUnicast() || ip.IsLoopback() && (literal.IsLoopback() || strings.EqualFold(host, "localhost")) {
			return nil
		}
		return errors.New("invalid node destination")
	}}
	return dialer.DialContext(ctx, network, address)
}

var nodeHostname = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*\.?$`)
var nodeAPIPath = regexp.MustCompile(`^/node/[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$`)

func nodeAuthority(node *database.Node) (string, error) {
	host := node.Address
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() && !ip.IsLoopback() {
			return "", errors.New("invalid node destination")
		}
		host = ip.String()
	} else if !nodeHostname.MatchString(host) || len(host) > 254 {
		return "", errors.New("invalid node address")
	}
	port := getNodePort(node)
	if port > 65535 {
		return "", errors.New("invalid node port")
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func (c *Client) doRequest(ctx context.Context, node *database.Node, method, endpoint string, body interface{}) (*http.Response, error) {
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(data)
	}
	return c.sendRequest(ctx, node, method, endpoint, bodyReader, "")
}

func (c *Client) sendRequest(ctx context.Context, node *database.Node, method, endpoint string, body io.Reader, encoding string) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	authority, err := nodeAuthority(node)
	if err != nil {
		return nil, err
	}
	path, query, _ := strings.Cut(endpoint, "?")
	if !nodeAPIPath.MatchString(path) {
		return nil, errors.New("invalid node API path")
	}
	target := url.URL{Scheme: "https", Host: authority, Path: path, RawQuery: query}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	// Request the real gowave-node release version instead of its compatibility version.
	req.Header.Set("X-Better-One", "true")

	if token, err := c.generateToken(); err == nil && token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	switch req.URL.Path {
	case GeocheckPath:
		if c.geocheckHTTPClient != nil {
			return c.geocheckHTTPClient.Do(req)
		}
	case startXrayPath:
		if c.startHTTPClient != nil {
			return c.startHTTPClient.Do(req)
		}
	}
	return c.httpClient.Do(req)
}

func getNodePort(node *database.Node) int {
	if node.Port != nil && *node.Port > 0 {
		return *node.Port
	}
	return 443
}

type NodeHealthCheckResult struct {
	IsAlive      bool
	StatusMsg    string
	XrayVersion  string
	NodeVersion  string
	NodeType     string
	IsCustomCore bool
	CoreSource   string
}

func (c *Client) CheckHealth(node *database.Node) (NodeHealthCheckResult, error) {
	return c.checkHealth(context.Background(), node)
}

func (c *Client) checkHealth(ctx context.Context, node *database.Node) (NodeHealthCheckResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Compatible node endpoint is /node/xray/healthcheck
	resp, err := c.doRequest(ctx, node, "GET", "/node/xray/healthcheck", nil)
	if err != nil {
		return NodeHealthCheckResult{IsAlive: false, StatusMsg: err.Error()}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return NodeHealthCheckResult{IsAlive: false, StatusMsg: fmt.Sprintf("Node returned status %d", resp.StatusCode)}, nil
	}

	var res struct {
		Response struct {
			IsAlive                  bool    `json:"isAlive"`
			XrayInternalStatusCached bool    `json:"xrayInternalStatusCached"`
			XrayVersion              *string `json:"xrayVersion"`
			NodeVersion              string  `json:"nodeVersion"`
			NodeType                 string  `json:"nodeType"`
			IsCustomCore             bool    `json:"isCustomCore"`
			CoreSource               string  `json:"coreSource"`
		} `json:"response"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res)

	alive := res.Response.IsAlive && res.Response.XrayInternalStatusCached
	msg := "OK"
	if !res.Response.XrayInternalStatusCached {
		alive = false
		msg = "Xray core is stopped"
	}

	xrayVer := ""
	if res.Response.XrayVersion != nil {
		xrayVer = *res.Response.XrayVersion
	}

	nodeType := strings.ToLower(res.Response.NodeType)
	if nodeType == "" {
		nodeType = "ts"
	}

	isCustom := res.Response.IsCustomCore
	if strings.Contains(strings.ToLower(xrayVer), "custom") || strings.Contains(strings.ToLower(xrayVer), "mod") {
		isCustom = true
	}

	return NodeHealthCheckResult{
		IsAlive:      alive,
		StatusMsg:    msg,
		XrayVersion:  xrayVer,
		NodeVersion:  res.Response.NodeVersion,
		NodeType:     nodeType,
		IsCustomCore: isCustom,
		CoreSource:   res.Response.CoreSource,
	}, nil
}

// CollectTorrentReports drains the agent's torrent-blocker reports
// (POST /node/plugin/torrent-blocker/collect). The agent forgets them once
// returned.
func (c *Client) CollectTorrentReports(node *database.Node) ([]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/plugin/torrent-blocker/collect", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}
	var res struct {
		Response struct {
			Reports []json.RawMessage `json:"reports"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Response.Reports, nil
}

func (c *Client) SyncPlugin(node *database.Node, payload map[string]interface{}) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/plugin/sync", payload)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK, nil
}

func (c *Client) StartXray(node *database.Node, payload map[string]interface{}) (bool, error) {
	return c.startXray(context.Background(), node, payload)
}

func (c *Client) startXray(ctx context.Context, node *database.Node, payload map[string]interface{}) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, startXrayRequestTimeout)
	defer cancel()
	data, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return false, err
	}
	compressed := encoder.EncodeAll(data, nil)
	if err := encoder.Close(); err != nil {
		return false, err
	}
	resp, err := c.sendRequest(ctx, node, http.MethodPost, startXrayPath, bytes.NewReader(compressed), "zstd")
	if err != nil {
		return false, err
	}
	if resp.StatusCode == http.StatusUnsupportedMediaType {
		// Older nodes can reject the encoding before processing the request.
		resp.Body.Close()
		resp, err = c.sendRequest(ctx, node, http.MethodPost, startXrayPath, bytes.NewReader(data), "")
	}
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		if len(body) > 0 {
			return false, fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
		}
		return false, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response struct {
			IsStarted bool    `json:"isStarted"`
			Error     *string `json:"error"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return true, nil
	}

	if !res.Response.IsStarted {
		msg := "failed to start xray"
		if res.Response.Error != nil && *res.Response.Error != "" {
			msg = *res.Response.Error
		}
		return false, errors.New(msg)
	}

	return true, nil
}

func (c *Client) StopXray(node *database.Node) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "GET", "/node/xray/stop", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK, nil
}

type NodeUserIPInfo struct {
	IP       string      `json:"ip"`
	LastSeen interface{} `json:"lastSeen"`
}

type NodeUserSession struct {
	UserID int              `json:"userId"`
	IPs    []NodeUserIPInfo `json:"ips"`
}

func (c *Client) GetUsersIpList(node *database.Node) ([]NodeUserSession, error) {
	return c.GetUsersIPListContext(context.Background(), node)
}

func (c *Client) GetUsersIPListContext(ctx context.Context, node *database.Node) ([]NodeUserSession, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "GET", "/node/stats/get-users-ip-list", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response struct {
			Users []struct {
				UserID interface{}      `json:"userId"`
				IPs    []NodeUserIPInfo `json:"ips"`
			} `json:"users"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}

	var users []NodeUserSession
	for _, u := range res.Response.Users {
		var uid int
		switch v := u.UserID.(type) {
		case float64:
			uid = int(v)
		case string:
			uid, _ = strconv.Atoi(v)
		}
		if uid > 0 {
			users = append(users, NodeUserSession{
				UserID: uid,
				IPs:    u.IPs,
			})
		}
	}
	return users, nil
}

func (c *Client) GetUserIpList(node *database.Node, userID string) ([]NodeUserIPInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/stats/get-user-ip-list", map[string]string{"userId": userID})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response struct {
			IPs []interface{} `json:"ips"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}

	var list []NodeUserIPInfo
	for _, item := range res.Response.IPs {
		switch v := item.(type) {
		case string:
			list = append(list, NodeUserIPInfo{IP: v, LastSeen: time.Now()})
		case map[string]interface{}:
			ip, _ := v["ip"].(string)
			lastSeen := v["lastSeen"]
			list = append(list, NodeUserIPInfo{IP: ip, LastSeen: lastSeen})
		}
	}
	return list, nil
}

func (c *Client) GetLogs(node *database.Node, logType string, lines int) ([]string, error) {
	if lines <= 0 {
		lines = 500
	}
	if logType == "" {
		logType = "xray"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("/node/logs?type=%s&lines=%d", url.QueryEscape(logType), lines)
	resp, err := c.doRequest(ctx, node, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response struct {
			Logs []string `json:"logs"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Response.Logs, nil
}

func (c *Client) CheckUpdates(node *database.Node, repo string) (map[string]interface{}, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	endpoint := "/node/updates/check"
	if repo != "" {
		endpoint += "?repo=" + url.QueryEscape(repo)
	}
	resp, err := c.doRequest(ctx, node, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response map[string]interface{}
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Response, nil
}

var errNodeLocalCore = errors.New("Xray core is managed locally")

func (c *Client) ApplyUpdate(node *database.Node, payload map[string]interface{}) (map[string]interface{}, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/updates/apply", payload)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The node explains failed installs as {"error": "..."}; without it the
		// dialog only shows the status code.
		var failure struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&failure) == nil && failure.Error != "" {
			if resp.StatusCode == http.StatusConflict && failure.Error == errNodeLocalCore.Error() {
				return nil, errNodeLocalCore
			}
			return nil, fmt.Errorf("node returned status %d: %s", resp.StatusCode, failure.Error)
		}
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response map[string]interface{}
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Response, nil
}

type NodeUserTraffic struct {
	Username string `json:"username"`
	Uplink   int64  `json:"uplink"`
	Downlink int64  `json:"downlink"`
}

type NodeSystemStatsResponse struct {
	Plugins *struct {
		TorrentBlocker *struct {
			ReportsCount int `json:"reportsCount"`
		} `json:"torrentBlocker"`
	} `json:"plugins,omitempty"`
	XrayInfo *struct {
		Uptime       int64 `json:"uptime"`
		NumGoroutine int   `json:"numGoroutine"`
		Alloc        int64 `json:"alloc"`
	} `json:"xrayInfo"`
	System *struct {
		Info *struct {
			Arch              string   `json:"arch"`
			CPUs              int      `json:"cpus"`
			CPUModel          string   `json:"cpuModel"`
			MemoryTotal       uint64   `json:"memoryTotal"`
			Hostname          string   `json:"hostname"`
			Platform          string   `json:"platform"`
			Release           string   `json:"release"`
			Type              string   `json:"type"`
			Version           string   `json:"version"`
			NetworkInterfaces []string `json:"networkInterfaces"`
		} `json:"info"`
		Stats *struct {
			MemoryFree uint64    `json:"memoryFree"`
			MemoryUsed uint64    `json:"memoryUsed"`
			Uptime     float64   `json:"uptime"`
			LoadAvg    []float64 `json:"loadAvg"`
			Interface  *struct {
				Interface     string `json:"interface"`
				RxBytesPerSec uint64 `json:"rxBytesPerSec"`
				TxBytesPerSec uint64 `json:"txBytesPerSec"`
				RxTotal       uint64 `json:"rxTotal"`
				TxTotal       uint64 `json:"txTotal"`
			} `json:"interface"`
		} `json:"stats"`
	} `json:"system"`
}

func (c *Client) GetSystemStats(node *database.Node) (*NodeSystemStatsResponse, error) {
	return c.getSystemStats(context.Background(), node)
}

func (c *Client) getSystemStats(ctx context.Context, node *database.Node) (*NodeSystemStatsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "GET", "/node/stats/get-system-stats", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response NodeSystemStatsResponse `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return &res.Response, nil
}

func (c *Client) GetUsersStats(node *database.Node, reset bool) ([]NodeUserTraffic, error) {
	return c.getUsersStats(context.Background(), node, reset)
}

func (c *Client) getUsersStats(ctx context.Context, node *database.Node, reset bool) ([]NodeUserTraffic, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/stats/get-users-stats", map[string]bool{"reset": reset})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response struct {
			Users []NodeUserTraffic `json:"users"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Response.Users, nil
}

type NodeTrafficEntry struct {
	Inbound  string `json:"inbound,omitempty"`
	Outbound string `json:"outbound,omitempty"`
	Downlink int64  `json:"downlink"`
	Uplink   int64  `json:"uplink"`
}

type NodeCombinedStatsResponse struct {
	Inbounds  []NodeTrafficEntry `json:"inbounds"`
	Outbounds []NodeTrafficEntry `json:"outbounds"`
}

func (c *Client) GetCombinedStats(node *database.Node, reset bool) (*NodeCombinedStatsResponse, error) {
	return c.getCombinedStats(context.Background(), node, reset)
}

func (c *Client) getCombinedStats(ctx context.Context, node *database.Node, reset bool) (*NodeCombinedStatsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/stats/get-combined-stats", map[string]bool{"reset": reset})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var res struct {
		Response NodeCombinedStatsResponse `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return &res.Response, nil
}

type NodeUserInboundData struct {
	Type       string  `json:"type"`
	Tag        string  `json:"tag"`
	Username   string  `json:"username"`
	UUID       string  `json:"uuid,omitempty"`
	Password   string  `json:"password,omitempty"`
	Flow       string  `json:"flow,omitempty"`
	CipherType *string `json:"cipherType,omitempty"`
	IVCheck    bool    `json:"ivCheck,omitempty"`
}

type NodeUserHashData struct {
	VlessUUID     string  `json:"vlessUuid"`
	PrevVlessUUID *string `json:"prevVlessUuid,omitempty"`
}

type AddUserRequestPayload struct {
	HashData NodeUserHashData         `json:"hashData"`
	Data     []map[string]interface{} `json:"data"`
}

type RemoveUserRequestPayload struct {
	Username string           `json:"username"`
	HashData NodeUserHashData `json:"hashData"`
}

func (c *Client) AddUser(node *database.Node, payload AddUserRequestPayload) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/handler/add-user", payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Response *struct {
			Success *bool   `json:"success"`
			Error   *string `json:"error"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && result.Response != nil && result.Response.Success != nil && !*result.Response.Success {
		if result.Response.Error != nil && *result.Response.Error != "" {
			return fmt.Errorf("node rejected user sync: %s", *result.Response.Error)
		}
		return fmt.Errorf("node rejected user sync")
	}
	return nil
}

func (c *Client) RemoveUser(node *database.Node, payload RemoveUserRequestPayload) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/handler/remove-user", payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ErrBulkUnsupported marks a node without the add-users/remove-users endpoints.
var ErrBulkUnsupported = errors.New("node does not support bulk user commands")

type BulkUserInbound struct {
	Type string `json:"type"`
	Tag  string `json:"tag"`
	Flow string `json:"flow"`
}

type BulkUserData struct {
	UserID         string `json:"userId"`
	HashUUID       string `json:"hashUuid"`
	VlessUUID      string `json:"vlessUuid"`
	TrojanPassword string `json:"trojanPassword"`
	SSPassword     string `json:"ssPassword"`
}

type BulkUser struct {
	InboundData []BulkUserInbound `json:"inboundData"`
	UserData    BulkUserData      `json:"userData"`
}

type AddUsersRequestPayload struct {
	AffectedInboundTags []string   `json:"affectedInboundTags"`
	Users               []BulkUser `json:"users"`
}

type BulkUserRef struct {
	UserID   string `json:"userId"`
	HashUUID string `json:"hashUuid"`
}

type RemoveUsersRequestPayload struct {
	Users []BulkUserRef `json:"users"`
}

func (c *Client) AddUsers(ctx context.Context, node *database.Node, payload AddUsersRequestPayload) error {
	return c.bulkUserCommand(ctx, node, "add-users", payload)
}

func (c *Client) RemoveUsers(ctx context.Context, node *database.Node, payload RemoveUsersRequestPayload) error {
	return c.bulkUserCommand(ctx, node, "remove-users", payload)
}

func (c *Client) bulkUserCommand(ctx context.Context, node *database.Node, command string, payload interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.doRequest(ctx, node, "POST", "/node/handler/"+command, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrBulkUnsupported
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}
	var result struct {
		Response *struct {
			Success *bool   `json:"success"`
			Error   *string `json:"error"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && result.Response != nil && result.Response.Success != nil && !*result.Response.Success {
		if result.Response.Error != nil && *result.Response.Error != "" {
			return fmt.Errorf("node rejected %s: %s", command, *result.Response.Error)
		}
		return fmt.Errorf("node rejected %s", command)
	}
	return nil
}
