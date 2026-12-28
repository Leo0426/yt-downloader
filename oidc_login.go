package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	oidcStart    = "/auth/oidc"
	oidcCallback = "/auth/oidc/callback"
	oidcCookie   = "__Host-ytd_oidc_flow"
	oidcLifetime = 5 * time.Minute
)

func openOIDCListener() (net.Listener, error) {
	listen := os.Getenv("YTDL_OIDC_LISTEN")
	if listen == "" {
		return nil, errors.New("需要为 OIDC 设置独立的 HTTPS 监听地址")
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("YTDL_OIDC_CERT_FILE"), os.Getenv("YTDL_OIDC_KEY_FILE"))
	if err != nil {
		return nil, errors.New("无法加载 OIDC HTTPS 证书")
	}
	return tls.Listen("tcp", listen, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
}

type oidcConfig struct {
	Issuer            string
	RedirectURI       string
	PublicRedirectURI string
	ClientID          string
	ClientSecret      string
}

type oidcFlow struct {
	verifier    string
	redirectURI string
	nonce       string
	expires     time.Time
}

type personalLogin struct {
	issuer         string
	origin         string
	publicOrigin   string
	publicPath     string
	publicRedirect string
	client         oauth2.Config
	verifier       *oidc.IDTokenVerifier
	bindingFile    string
	http           *http.Client
	mu             sync.Mutex
	pending        map[string]oidcFlow
}

func loadPersonalLogin(file string) (*personalLogin, error) {
	if file == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.New("无法读取 OIDC 配置")
	}
	var c oidcConfig
	if json.Unmarshal(raw, &c) != nil {
		return nil, errors.New("OIDC 配置无效")
	}
	issuer, issuerValid := oidcURL(c.Issuer)
	redirect, redirectValid := oidcURL(c.RedirectURI)
	if !issuerValid || !redirectValid || strings.HasSuffix(issuer.Path, "/") ||
		redirect.Path != oidcCallback || c.ClientID == "" || len(c.ClientSecret) < 32 {
		return nil, errors.New("OIDC 配置无效")
	}
	var publicOrigin, publicPath string
	if c.PublicRedirectURI != "" {
		public, valid := oidcURL(c.PublicRedirectURI)
		if !valid || path.Clean(public.Path) != public.Path || !strings.HasSuffix(public.Path, oidcCallback) ||
			strings.EqualFold(public.Host, redirect.Host) {
			return nil, errors.New("公网 OIDC 回调地址无效")
		}
		publicOrigin = "https://" + strings.ToLower(public.Host)
		publicPath = strings.TrimSuffix(public.Path, oidcCallback) + "/"
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	base := c.Issuer + "/protocol/openid-connect/"
	ctx := oidc.ClientContext(context.Background(), client)
	keys := oidc.NewRemoteKeySet(ctx, base+"certs")
	return &personalLogin{
		issuer: c.Issuer, origin: "https://" + strings.ToLower(redirect.Host), http: client,
		publicOrigin: publicOrigin, publicPath: publicPath, publicRedirect: c.PublicRedirectURI,
		client: oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.RedirectURI,
			Scopes: []string{oidc.ScopeOpenID}, Endpoint: oauth2.Endpoint{
				AuthURL: base + "auth", TokenURL: base + "token", AuthStyle: oauth2.AuthStyleInHeader}},
		verifier:    oidc.NewVerifier(c.Issuer, keys, &oidc.Config{ClientID: c.ClientID, SupportedSigningAlgs: []string{oidc.RS256}}),
		bindingFile: filepath.Join(filepath.Dir(file), "bindings.json"), pending: make(map[string]oidcFlow),
	}, nil
}

func oidcURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.RawPath == "" && !strings.ContainsAny(u.Path, "\\") && !u.ForceQuery && u.RawQuery == "" && !strings.Contains(raw, "#")
}

func (s *personalLogin) start(w http.ResponseWriter, r *http.Request, public bool) {
	client := s.client
	if public {
		client.RedirectURL = s.publicRedirect
	}
	state, flow := rand.Text(), oidcFlow{
		verifier: oauth2.GenerateVerifier(), redirectURI: client.RedirectURL,
		nonce: rand.Text(), expires: time.Now().Add(oidcLifetime),
	}
	s.mu.Lock()
	for key, f := range s.pending {
		if !time.Now().Before(f.expires) {
			delete(s.pending, key)
		}
	}
	if len(s.pending) >= 2048 {
		s.mu.Unlock()
		http.Error(w, "登录繁忙，请稍后重试", http.StatusServiceUnavailable)
		return
	}
	s.pending[state] = flow
	s.mu.Unlock()

	setOIDCFlowCookie(w, state, int(oidcLifetime.Seconds()))
	http.Redirect(w, r, client.AuthCodeURL(state, oauth2.S256ChallengeOption(flow.verifier), oidc.Nonce(flow.nonce)), http.StatusSeeOther)
}

func setOIDCFlowCookie(w http.ResponseWriter, value string, lifetime int) {
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Path: "/", Value: value, MaxAge: lifetime,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *personalLogin) consume(r *http.Request, state, redirectURI string) (oidcFlow, bool) {
	browser, err := r.Cookie(oidcCookie)
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(browser.Value)) != 1 {
		return oidcFlow{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	flow, found := s.pending[state]
	if !found || flow.redirectURI != redirectURI {
		return oidcFlow{}, false
	}
	delete(s.pending, state)
	return flow, time.Now().Before(flow.expires)
}

func (s *personalLogin) complete(w http.ResponseWriter, r *http.Request, store *identityStore, public bool) {
	client, landing := s.client, "/"
	if public {
		client.RedirectURL, landing = s.publicRedirect, s.publicPath
	}
	query := r.URL.Query()
	if query.Get("iss") != s.issuer {
		http.Error(w, "登录响应无效", http.StatusBadRequest)
		return
	}
	flow, ok := s.consume(r, query.Get("state"), client.RedirectURL)
	if !ok || query.Get("code") == "" {
		http.Error(w, "登录请求已过期，请重新登录", http.StatusBadRequest)
		return
	}
	setOIDCFlowCookie(w, "", -1)
	started := time.Now()
	ctx := oidc.ClientContext(r.Context(), s.http)
	tokens, err := client.Exchange(ctx, query.Get("code"), oauth2.VerifierOption(flow.verifier))
	if err != nil {
		http.Error(w, "认证中心暂时无法完成登录", http.StatusUnauthorized)
		return
	}
	subject, roles, expires, err := s.centralClaims(ctx, tokens, flow.nonce)
	if err != nil {
		http.Error(w, "登录身份无效或未授予工作台权限", http.StatusForbidden)
		return
	}
	lease := &centralLease{subject: subject, roles: roles, refreshToken: tokens.RefreshToken,
		validUntil: expires, checkedAt: started}
	if !store.issueOIDC(w, r, lease) {
		http.Error(w, "此统一账号尚未绑定应用账号", http.StatusForbidden)
		return
	}
	http.Redirect(w, r, landing, http.StatusSeeOther)
}

func (s *personalLogin) centralClaims(ctx context.Context, tokens *oauth2.Token, nonce string) (string, []string, time.Time, error) {
	raw, _ := tokens.Extra("id_token").(string)
	id, err := s.verifier.Verify(ctx, raw)
	var claims struct {
		Party         string                              `json:"azp"`
		Type          string                              `json:"typ"`
		EmailVerified bool                                `json:"email_verified"`
		Access        map[string]struct{ Roles []string } `json:"resource_access"`
	}
	clientID := s.client.ClientID
	if err != nil || id.Claims(&claims) != nil || id.Subject == "" || (nonce != "" && id.Nonce != nonce) ||
		!slices.Equal(id.Audience, []string{clientID}) || claims.Party != clientID || claims.Type != "ID" {
		return "", nil, time.Time{}, errors.New("invalid OIDC identity")
	}
	roles := centralBusinessRoles(claims.Access[clientID].Roles)
	if !claims.EmailVerified || len(roles) == 0 || tokens.RefreshToken == "" {
		return "", nil, time.Time{}, errors.New("OIDC permissions missing")
	}
	return id.Subject, roles, id.Expiry, nil
}

func centralBusinessRoles(roles []string) []string {
	if !slices.Contains(roles, "login") {
		return nil
	}
	for _, role := range []string{"admin", "operator", "viewer"} {
		if slices.Contains(roles, role) {
			return []string{role}
		}
	}
	return nil
}

func (s *personalLogin) bindings() (map[string]string, error) {
	raw, err := os.ReadFile(s.bindingFile)
	if err != nil {
		return nil, err
	}
	var bindings map[string]string
	if json.Unmarshal(raw, &bindings) != nil || bindings == nil {
		return nil, errors.New("OIDC 账户绑定无效")
	}
	targets := make(map[string]bool)
	for source, target := range bindings {
		if strings.TrimSpace(source) == "" || target == "" || targets[target] {
			return nil, errors.New("OIDC 账户绑定无效")
		}
		targets[target] = true
	}
	return bindings, nil
}
