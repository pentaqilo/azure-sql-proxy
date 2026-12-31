package main

import (
	"context"
	"errors"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"sync"
	"time"
)

type identity struct {
	sync.Mutex
	cred   azcore.TokenCredential
	cached azcore.AccessToken
}

func credential(src, tenant string) (azcore.TokenCredential, error) {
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
	case "device-code":
		return azidentity.NewDeviceCodeCredential(&azidentity.DeviceCodeCredentialOptions{TenantID: tenant})
	case "interactive":
		return azidentity.NewInteractiveBrowserCredential(&azidentity.InteractiveBrowserCredentialOptions{TenantID: tenant})
	}
	return nil, errors.New("unknown credential source")
}
func (i *identity) token(ctx context.Context) (string, error) {
	i.Lock()
	defer i.Unlock()
	if time.Until(i.cached.ExpiresOn) < 5*time.Minute {
		refreshes.Add(1)
		t, e := i.cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://database.windows.net/.default"}})
		if e != nil || t.Token == "" {
			refreshErrors.Add(1)
			return "", errors.New("Entra token unavailable; check az login and tenant")
		}
		i.cached = t
	}
	return i.cached.Token, nil
}
