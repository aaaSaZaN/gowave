package keygen

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"testing"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestNodeCredentials(t *testing.T) {
	db := testdb.Open(t)
	master, err := NewService(db).GetMasterKeygen()
	if err != nil {
		t.Fatal(err)
	}
	// Reopening the service must preserve the trust anchor for existing nodes.
	service := NewService(db)
	var count int64
	if err := db.Model(&database.Keygen{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("master records = %d, err = %v", count, err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(master.CACert)) {
		t.Fatal("invalid CA")
	}
	verify := func(cert, key string, usage x509.ExtKeyUsage) {
		t.Helper()
		pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
			t.Fatal(err)
		}
	}
	verify(master.ClientCert, master.ClientKey, x509.ExtKeyUsageClientAuth)
	var previous string
	for range 2 {
		secret, err := service.GenerateNodeSecretKey()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(secret)
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]string
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload) != 4 || payload["caCertPem"] != master.CACert || payload["jwtPublicKey"] == "" || payload["jwtPublicKey"] != master.PubKey {
			t.Fatal("unexpected node secret fields or trust material")
		}
		verify(payload["nodeCertPem"], payload["nodeKeyPem"], x509.ExtKeyUsageServerAuth)
		if payload["nodeKeyPem"] == previous {
			t.Fatal("reused node key")
		}
		previous = payload["nodeKeyPem"]
	}
}

func TestNodeCertificateRejectsInvalidCA(t *testing.T) {
	cert, key, _, _, err := generateMasterCerts()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, cert, key string }{
		{"missing certificate", "", key}, {"invalid certificate", key, key},
		{"missing key", cert, ""}, {"invalid key", cert, cert},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if c, k, err := generateNodeCert(tc.cert, tc.key); err == nil || c != "" || k != "" {
				t.Fatal("expected failure without credentials")
			}
		})
	}
}
