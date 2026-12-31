package identity

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

type stubCredential struct {
	calls   int
	expires time.Time
}

func (s *stubCredential) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	s.calls++
	return azcore.AccessToken{Token: "test", ExpiresOn: s.expires}, nil
}

func TestNonInteractiveCredentials(t *testing.T) {
	for _, src := range []string{"device-code", "interactive"} {
		if _, err := Credential(src, ""); err == nil || !strings.Contains(err.Error(), "az login") {
			t.Fatal(src, err)
		}
	}
	c := &stubCredential{}
	p := New(c)
	if _, err := p.Token(t.Context()); err == nil || !strings.Contains(err.Error(), "az login") {
		t.Fatal("expired token", err)
	}
	c.expires = time.Now().Add(time.Hour)
	for range 2 {
		if token, err := p.Token(t.Context()); err != nil || token != "test" {
			t.Fatal(err)
		}
	}
	if c.calls != 2 {
		t.Fatal("expected startup token reuse", c.calls)
	}
}
