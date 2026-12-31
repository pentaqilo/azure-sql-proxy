package proxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"azure-sql-proxy/internal/azure/discovery"
	"azure-sql-proxy/internal/localtls"
	"azure-sql-proxy/internal/transport"
)

const account = "sample.documents.azure.com"

// The SOCKS5 fixture routes only the synthetic Private Endpoint to the local TLS server.
func cosmosTunnel(t *testing.T, dest string) (proxy.ContextDialer, string) {
	t.Helper()
	l := listener(t)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(15 * time.Second))
				var greeting [3]byte
				if _, err := io.ReadFull(c, greeting[:]); err != nil || greeting != [3]byte{5, 1, 0} {
					return
				}
				c.Write([]byte{5, 0})
				var req [10]byte
				if _, err := io.ReadFull(c, req[:]); err != nil || req != [10]byte{5, 1, 0, 1, 10, 1, 2, 3, 1, 187} {
					return
				}
				upstream, err := net.Dial("tcp", dest)
				if err != nil {
					return
				}
				defer upstream.Close()
				c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
				transport.Relay(0, c, upstream, false)
			}()
		}
	}()
	dial, err := proxy.SOCKS5("tcp", l.Addr().String(), nil, &net.Dialer{})
	if err != nil {
		t.Fatal(err)
	}
	return dial.(proxy.ContextDialer), l.Addr().String()
}

func TestCosmosGateway(t *testing.T) {
	var reads atomic.Int32
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != account || strings.TrimSuffix(r.Host, ":443") != account || r.URL.Path != "/" || r.Header.Get("Authorization") == "" {
			w.WriteHeader(400)
			return
		}
		reads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"sample","_rid":"sample","readableLocations":[{"name":"Local","databaseAccountEndpoint":"https://sample.documents.azure.com/"}],"writableLocations":[{"name":"Local","databaseAccountEndpoint":"https://sample.documents.azure.com/"}],"userConsistencyPolicy":{"defaultConsistencyLevel":"Session"}}`)
	}))
	cert, err := localtls.TemporaryCertificate()
	if err != nil {
		t.Fatal(err)
	}
	cert.Leaf.DNSNames = []string{account}
	der, err := x509.CreateCertificate(rand.Reader, cert.Leaf, cert.Leaf, cert.Leaf.PublicKey, cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert.Certificate[0] = der
	cert.Leaf = nil
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	upstream.StartTLS()
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	dial, socks := cosmosTunnel(t, upstream.Listener.Addr().String())
	p := Instance{Host: account, Engine: discovery.Cosmos, Target: "10.1.2.3:443", Dial: dial, SocksAddress: socks, Timeout: 5 * time.Second, Limit: 8, Roots: roots}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := p.TestConnection(ctx); err != nil {
		t.Fatal(err)
	}
	p.Host = "other.documents.azure.com"
	if err := p.TestConnection(ctx); err == nil {
		t.Fatal("doctor accepted mismatched TLS hostname")
	}
	p.Host = account
	if reads.Load() != 0 {
		t.Fatal("doctor sent an application request")
	}
	front := listener(t)
	var listeners, workers sync.WaitGroup
	p.Start(ctx, front, &listeners, &workers)
	defer func() { cancel(); listeners.Wait(); workers.Wait() }()
	proxyURL := &url.URL{Scheme: "http", Host: front.Addr().String()}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{RootCAs: roots}, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+account+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "synthetic")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || reads.Load() != 1 {
		t.Fatal(resp.Status)
	}
	t.Run("DotNetSDK", func(t *testing.T) {
		dll := os.Getenv("COSMOS_TEST_DLL")
		if dll == "" {
			t.Skip("set COSMOS_TEST_DLL to run Microsoft.Azure.Cosmos")
		}
		cmd := exec.CommandContext(ctx, "dotnet", dll, proxyURL.Port(), fmt.Sprintf("%X", sha256.Sum256(der)))
		cmd.Env = append(os.Environ(), "COSMOS_DISABLE_IMDS_ACCESS=true")
		out, err := cmd.CombinedOutput()
		if err != nil || reads.Load() < 2 {
			t.Fatalf("SDK: %v %s", err, out)
		}
		t.Log(string(out))
	})
}
