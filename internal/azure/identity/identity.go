package identity

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"

	"azure-sql-proxy/internal/metrics"
)

func New(cred azcore.TokenCredential) *Provider { return &Provider{cred: cred} }

type Provider struct {
	sync.Mutex
	cred   azcore.TokenCredential
	cached azcore.AccessToken
}

func Credential(src, tenant string) (azcore.TokenCredential, error) {
	switch src {
	case "azure-cli":
		return azidentity.NewAzureCLICredential(&azidentity.AzureCLICredentialOptions{TenantID: tenant})
	case "default":
		return azidentity.NewDefaultAzureCredential(&azidentity.DefaultAzureCredentialOptions{TenantID: tenant})
	case "environment":
		return azidentity.NewEnvironmentCredential(nil)
	case "managed-identity":
		return azidentity.NewManagedIdentityCredential(nil)
	case "workload-identity":
		return azidentity.NewWorkloadIdentityCredential(&azidentity.WorkloadIdentityCredentialOptions{TenantID: tenant})
	case "device-code", "interactive":
		return nil, errors.New("interactive credentials are disabled. Run az login separately and use --credential-source=azure-cli")
	}
	return nil, errors.New("unknown credential source")
}

func (i *Provider) Token(ctx context.Context) (string, error) {
	i.Lock()
	defer i.Unlock()
	if time.Until(i.cached.ExpiresOn) < 5*time.Minute {
		metrics.Refreshes.Add(1)
		t, e := i.cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://database.windows.net/.default"}})
		if e != nil || t.Token == "" || !t.ExpiresOn.After(time.Now()) {
			metrics.RefreshErrors.Add(1)
			return "", errors.New("Entra token unavailable. For Azure CLI, run az login separately and verify the tenant. Otherwise check the configured workload, managed identity or environment credentials")
		}
		i.cached = t
	}
	return i.cached.Token, nil
}
