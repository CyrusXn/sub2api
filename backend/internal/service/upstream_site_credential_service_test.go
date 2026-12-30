package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type upstreamSiteCredentialRepoStub struct {
	mu          sync.Mutex
	notices     []string
	guardErr    error
	sites       []UpstreamSiteCredentialSummary
	credentials map[string]*UpstreamSiteCredential
}

func (r *upstreamSiteCredentialRepoStub) ListSites(context.Context, bool) ([]UpstreamSiteCredentialSummary, error) {
	return append([]UpstreamSiteCredentialSummary(nil), r.sites...), nil
}

func (r *upstreamSiteCredentialRepoStub) GetByHost(_ context.Context, host string) (*UpstreamSiteCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	credential := r.credentials[host]
	if credential == nil {
		return nil, nil
	}
	copy := *credential
	return &copy, nil
}

func (r *upstreamSiteCredentialRepoStub) Upsert(_ context.Context, credential *UpstreamSiteCredential) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.credentials == nil {
		r.credentials = make(map[string]*UpstreamSiteCredential)
	}
	copy := *credential
	if old := r.credentials[credential.Host]; old != nil && !credential.ResetLogin {
		copy.LoginGuard, copy.UpdatedAt = old.LoginGuard, old.UpdatedAt
	} else {
		copy.UpdatedAt = time.Now()
	}
	r.credentials[credential.Host] = &copy
	return nil
}

func (r *upstreamSiteCredentialRepoStub) BeginLogin(_ context.Context, host string, version time.Time, attempt string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.credentials[host]
	if r.guardErr != nil || c == nil || c.LoginGuard != "" || !c.UpdatedAt.Equal(version) {
		return false, r.guardErr
	}
	c.LoginGuard = attempt
	return true, nil
}

func (r *upstreamSiteCredentialRepoStub) FinishLogin(_ context.Context, host string, version time.Time, attempt, notice string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.credentials[host]
	if c == nil || !c.UpdatedAt.Equal(version) || (c.LoginGuard != attempt && !(attempt == "" && notice != "" && c.LoginGuard != "paused")) {
		return false, nil
	}
	c.LoginGuard = ""
	if notice != "" {
		c.LoginGuard = "paused"
		r.notices = append(r.notices, notice)
	}
	return true, nil
}

func (r *upstreamSiteCredentialRepoStub) Delete(_ context.Context, host string) error {
	delete(r.credentials, host)
	return nil
}

type upstreamSiteCredentialEncryptorStub struct{}

func (upstreamSiteCredentialEncryptorStub) Encrypt(value string) (string, error) {
	return "cipher:" + value, nil
}

func (upstreamSiteCredentialEncryptorStub) Decrypt(value string) (string, error) {
	if len(value) < len("cipher:") || value[:len("cipher:")] != "cipher:" {
		return "", errors.New("invalid ciphertext")
	}
	return value[len("cipher:"):], nil
}

func TestUpstreamSiteCredentialServiceUpsertNormalizesHostAndPreservesPassword(t *testing.T) {
	repo := &upstreamSiteCredentialRepoStub{}
	svc := NewUpstreamSiteCredentialService(repo, upstreamSiteCredentialEncryptorStub{})

	result, err := svc.Upsert(context.Background(), UpstreamSiteCredentialInput{
		BaseURL:  "https://VOVOAPI.com/v1",
		Username: " admin@example.com ",
		Password: " secret ",
	})

	require.NoError(t, err)
	require.Equal(t, "vovoapi.com", result.Host)
	require.Equal(t, "https://vovoapi.com", result.WebsiteURL)
	require.Equal(t, "admin@example.com", result.LoginUsername)
	require.True(t, result.HasPassword)
	require.Equal(t, "cipher: secret ", repo.credentials["vovoapi.com"].PasswordCiphertext)
}

func TestUpstreamSiteCredentialServiceBlankPasswordPreservesExistingCiphertext(t *testing.T) {
	repo := &upstreamSiteCredentialRepoStub{credentials: map[string]*UpstreamSiteCredential{
		"vovoapi.com": {
			Host:               "vovoapi.com",
			LoginUsername:      "old@example.com",
			PasswordCiphertext: "cipher:old-password",
		},
	}}
	svc := NewUpstreamSiteCredentialService(repo, upstreamSiteCredentialEncryptorStub{})

	_, err := svc.Upsert(context.Background(), UpstreamSiteCredentialInput{
		BaseURL:  "https://vovoapi.com",
		Username: "new@example.com",
	})

	require.NoError(t, err)
	require.Equal(t, "new@example.com", repo.credentials["vovoapi.com"].LoginUsername)
	require.Equal(t, "cipher:old-password", repo.credentials["vovoapi.com"].PasswordCiphertext)
}

func TestUpstreamSiteCredentialServiceResolveReturnsDecryptedCredential(t *testing.T) {
	repo := &upstreamSiteCredentialRepoStub{credentials: map[string]*UpstreamSiteCredential{
		"vovoapi.com": {
			Host:               "vovoapi.com",
			LoginUsername:      "admin@example.com",
			PasswordCiphertext: "cipher:secret",
		},
	}}
	svc := NewUpstreamSiteCredentialService(repo, upstreamSiteCredentialEncryptorStub{})

	credential, err := svc.Resolve(context.Background(), "https://vovoapi.com/v1")

	require.NoError(t, err)
	require.Equal(t, "admin@example.com", credential.Username)
	require.Equal(t, "secret", credential.Password)
}

func TestUpstreamSiteCredentialServiceDeleteUsesNormalizedHost(t *testing.T) {
	repo := &upstreamSiteCredentialRepoStub{credentials: map[string]*UpstreamSiteCredential{
		"vovoapi.com": {Host: "vovoapi.com"},
	}}
	svc := NewUpstreamSiteCredentialService(repo, upstreamSiteCredentialEncryptorStub{})

	err := svc.Delete(context.Background(), "HTTPS://VOVOAPI.COM/v1")

	require.NoError(t, err)
	require.Empty(t, repo.credentials)
}

func TestUpstreamSiteProtocolForHostClassifiesPiteAsNewAPI(t *testing.T) {
	require.Equal(t, "newapi", upstreamSiteProtocolForHost("ai.pite.chat"))
	require.Equal(t, "newapi", upstreamSiteProtocolForHost(" API.AIGCLINK.XYZ "))
	require.Equal(t, "innom", upstreamSiteProtocolForHost("vovoapi.com"))
}

func TestDefaultUpstreamSiteDisplayNameExtractsBracketedAccountName(t *testing.T) {
	require.Equal(t, "鱼鱼", defaultUpstreamSiteDisplayName([]string{"【鱼鱼】008 bugteam", "其他账号"}, "sub.anzhiyu.com"))
	require.Equal(t, "vovoapi.com", defaultUpstreamSiteDisplayName([]string{"没有括号"}, "vovoapi.com"))
}
