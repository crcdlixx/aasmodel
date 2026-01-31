package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"aasmodel/internal/config"
	"aasmodel/internal/keystore"
)

type Server struct {
	cfg    config.Config
	ks     *keystore.Store
	logger *slog.Logger
	srv    *http.Server

	mu      sync.RWMutex
	clients map[string]*http.Client
}

func NewServer(cfg config.Config, ks *keystore.Store, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		cfg:     cfg,
		ks:      ks,
		logger:  logger,
		clients: map[string]*http.Client{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleRoot)
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/v1/models", s.handleModels)
	mux.HandleFunc("/v1/aasmodel/balance", s.handleBalance)
	mux.HandleFunc("/v1/", s.handleProxy)

	s.srv = &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

func (s *Server) ListenAndServe() error {
	s.logger.Info("listening", "addr", s.cfg.Listen)
	return s.srv.ListenAndServe()
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("aasmodel proxy\n"))
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if s.cfg.RequireKey && !s.authorize(r) {
		unauthorized(w)
		return
	}
	type model struct {
		ID     string `json:"id"`
		Object string `json:"object"`
	}
	type resp struct {
		Object string  `json:"object"`
		Data   []model `json:"data"`
	}
	out := resp{Object: "list"}
	for alias := range s.cfg.Aliases {
		out.Data = append(out.Data, model{ID: alias, Object: "model"})
	}
	b, _ := json.Marshal(out)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (s *Server) handleBalance(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.RequireKey {
		http.Error(w, "require_key is false", http.StatusBadRequest)
		return
	}
	key, ok := bearerToken(r)
	if !ok || s.ks == nil {
		unauthorized(w)
		return
	}
	rec, ok := s.ks.Lookup(key)
	if !ok {
		unauthorized(w)
		return
	}
	type out struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Balance   int64  `json:"balance"`
		Unlimited bool   `json:"unlimited"`
	}
	b, _ := json.Marshal(out{ID: rec.ID, Name: rec.Name, Balance: rec.Balance, Unlimited: rec.Unlimited})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	var clientKey string
	if s.cfg.RequireKey {
		k, ok := bearerToken(r)
		if !ok || s.ks == nil || !s.ks.Verify(k) {
			unauthorized(w)
			return
		}
		clientKey = k
	}
	if s.cfg.RequireKey && clientKey == "" {
		unauthorized(w)
		return
	}

	var body []byte
	if r.Body != nil {
		defer r.Body.Close()
		b, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}
		body = b
	}

	alias, aliasCfg, target, outBody, didRewrite, err := s.chooseAndRewrite(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !didRewrite {
		outBody = body
	}

	up, ok := s.cfg.Upstreams[target.Upstream]
	if !ok {
		http.Error(w, "unknown upstream", http.StatusBadRequest)
		return
	}
	upKey := up.APIKey
	if upKey == "" && up.APIKeyEnv != "" {
		upKey = strings.TrimSpace(os.Getenv(up.APIKeyEnv))
	}
	if upKey == "" {
		http.Error(w, "upstream api key missing", http.StatusBadGateway)
		return
	}

	upURL, err := joinURL(up.BaseURL, r.URL.Path)
	if err != nil {
		http.Error(w, "invalid upstream base_url", http.StatusBadGateway)
		return
	}
	upURL.RawQuery = mergeQuery(r.URL.RawQuery, up.DefaultQS)

	var bodyReader io.Reader
	if len(outBody) > 0 && r.Method != http.MethodGet && r.Method != http.MethodHead {
		bodyReader = bytes.NewReader(outBody)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, upURL.String(), bodyReader)
	if err != nil {
		http.Error(w, "failed to build request", http.StatusInternalServerError)
		return
	}
	copyHeaders(req.Header, r.Header)
	stripHopHeaders(req.Header)
	req.Header.Del("Content-Length")
	req.Header.Set("Accept-Encoding", "identity")

	authHeader := up.AuthHeader
	if authHeader == "" {
		authHeader = "Authorization"
	}
	authPrefix := up.AuthPrefix
	if authPrefix == "" {
		authPrefix = "Bearer"
	}
	if !strings.EqualFold(authHeader, "Authorization") {
		req.Header.Del("Authorization")
	}
	req.Header.Set(authHeader, authPrefix+" "+upKey)

	for k, v := range up.Headers {
		req.Header.Set(k, v)
	}

	client := s.clientFor(target.Upstream, up.TimeoutSecs)
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	stripHopHeaders(resp.Header)
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}

	ct := resp.Header.Get("Content-Type")
	isStream := strings.Contains(ct, "text/event-stream")

	pricePer1K := s.cfg.DefaultPricePer1K
	if alias != "" {
		pricePer1K = aliasCfg.PricePer1KTokens
	}
	if pricePer1K < 0 {
		http.Error(w, "invalid price_per_1k_tokens", http.StatusInternalServerError)
		return
	}

	// If we need to bill or rewrite JSON, buffer the response.
	needJSONBuffer := (!isStream) && strings.Contains(ct, "application/json") && (pricePer1K > 0 || (didRewrite && s.cfg.RewriteModel.Response))
	if needJSONBuffer {
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			http.Error(w, "failed to read upstream response", http.StatusBadGateway)
			return
		}

		if pricePer1K > 0 && s.ks != nil && clientKey != "" {
			tokens, ok := extractUsageTokens(b)
			if ok {
				cost := costFromTokens(tokens, pricePer1K)
				if cost > 0 {
					newBal, ok := s.ks.Debit(clientKey, cost)
					if !ok {
						http.Error(w, "billing key invalid", http.StatusUnauthorized)
						return
					}
					w.Header().Set("X-AASModel-Cost", fmt.Sprintf("%d", cost))
					w.Header().Set("X-AASModel-Balance", fmt.Sprintf("%d", newBal))
				}
			}
		}

		if didRewrite && s.cfg.RewriteModel.Response {
			if b2, ok := rewriteJSONModel(b, alias); ok {
				b = b2
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(b)
		return
	}

	w.WriteHeader(resp.StatusCode)

	if didRewrite && s.cfg.RewriteModel.Stream && isStream {
		tokens, err := streamSSEAndTrackUsage(w, resp.Body, alias, true)
		if err != nil {
			s.logger.Warn("stream proxy failed", "err", err)
			return
		}
		s.billStreamIfNeeded(clientKey, pricePer1K, tokens)
		return
	}
	if isStream {
		tokens, err := streamSSEAndTrackUsage(w, resp.Body, alias, false)
		if err != nil {
			s.logger.Warn("stream proxy failed", "err", err)
			return
		}
		s.billStreamIfNeeded(clientKey, pricePer1K, tokens)
		return
	}

	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) billStreamIfNeeded(clientKey string, pricePer1K int64, tokens int64) {
	if pricePer1K <= 0 || tokens <= 0 || s.ks == nil || clientKey == "" {
		return
	}
	cost := costFromTokens(tokens, pricePer1K)
	if cost <= 0 {
		return
	}
	newBal, ok := s.ks.Debit(clientKey, cost)
	if !ok {
		s.logger.Warn("stream billing failed (invalid key?)")
		return
	}
	s.logger.Info("billed stream", "tokens", tokens, "cost", cost, "balance", newBal)
}

func (s *Server) authorize(r *http.Request) bool {
	if s.ks == nil {
		return false
	}
	k, ok := bearerToken(r)
	if !ok {
		return false
	}
	return s.ks.Verify(k)
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":{"message":"unauthorized","type":"auth_error"}}`))
}

type chosenTarget struct {
	Upstream string
	Model    string
}

func (s *Server) chooseAndRewrite(body []byte) (alias string, aliasCfg config.AliasConfig, target chosenTarget, outBody []byte, didRewrite bool, err error) {
	if len(body) == 0 {
		return "", config.AliasConfig{}, chosenTarget{Upstream: s.cfg.DefaultUpstream}, nil, false, nil
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return "", config.AliasConfig{}, chosenTarget{Upstream: s.cfg.DefaultUpstream}, nil, false, nil
	}
	rawModel, _ := m["model"].(string)
	if rawModel == "" {
		return "", config.AliasConfig{}, chosenTarget{Upstream: s.cfg.DefaultUpstream}, nil, false, nil
	}
	cfg, ok := s.cfg.Aliases[rawModel]
	if !ok {
		if s.cfg.AllowPassthrough {
			return "", config.AliasConfig{}, chosenTarget{Upstream: s.cfg.DefaultUpstream}, nil, false, nil
		}
		return "", config.AliasConfig{}, chosenTarget{}, nil, false, fmt.Errorf("unknown model alias: %s", rawModel)
	}

	entries := make([]config.AliasEntry, 0, len(cfg.Targets))
	if cfg.Group != "" {
		groupEntries, ok := s.cfg.Groups[cfg.Group]
		if !ok {
			return "", config.AliasConfig{}, chosenTarget{}, nil, false, fmt.Errorf("unknown group: %s", cfg.Group)
		}
		entries = append(entries, groupEntries...)
	}
	entries = append(entries, cfg.Targets...)
	if len(entries) == 0 {
		return "", config.AliasConfig{}, chosenTarget{}, nil, false, fmt.Errorf("alias has no targets: %s", rawModel)
	}

	entry, err := pickWeighted(entries)
	if err != nil {
		return "", config.AliasConfig{}, chosenTarget{}, nil, false, err
	}
	m["model"] = entry.Model
	outBody, err = json.Marshal(m)
	if err != nil {
		return "", config.AliasConfig{}, chosenTarget{}, nil, false, err
	}
	return rawModel, cfg, chosenTarget{Upstream: entry.Upstream, Model: entry.Model}, outBody, true, nil
}

func pickWeighted(entries []config.AliasEntry) (config.AliasEntry, error) {
	total := 0
	for _, e := range entries {
		if e.Weight <= 0 {
			continue
		}
		total += e.Weight
	}
	if total <= 0 {
		return config.AliasEntry{}, errors.New("alias entries have no positive weight")
	}
	r := rand.IntN(total)
	acc := 0
	for _, e := range entries {
		if e.Weight <= 0 {
			continue
		}
		acc += e.Weight
		if r < acc {
			return e, nil
		}
	}
	return entries[len(entries)-1], nil
}

func (s *Server) clientFor(upstream string, timeoutSecs int) *http.Client {
	s.mu.RLock()
	c := s.clients[upstream]
	s.mu.RUnlock()
	if c != nil {
		return c
	}

	timeout := 120 * time.Second
	if timeoutSecs > 0 {
		timeout = time.Duration(timeoutSecs) * time.Second
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          256,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	c = &http.Client{Transport: tr, Timeout: timeout}
	s.mu.Lock()
	s.clients[upstream] = c
	s.mu.Unlock()
	return c
}

func joinURL(base string, path string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	basePath := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(basePath, "/v1") && strings.HasPrefix(path, "/v1/") {
		path = strings.TrimPrefix(path, "/v1")
	}
	u.Path = basePath + path
	return u, nil
}

func mergeQuery(raw string, defaults map[string]string) string {
	if len(defaults) == 0 {
		return raw
	}
	q, _ := url.ParseQuery(raw)
	for k, v := range defaults {
		if _, exists := q[k]; !exists {
			q.Set(k, v)
		}
	}
	return q.Encode()
}

var hopHeaders = map[string]struct{}{
	"Connection":          {},
	"Proxy-Connection":    {},
	"Keep-Alive":          {},
	"Proxy-Authenticate":  {},
	"Proxy-Authorization": {},
	"Te":                  {},
	"Trailer":             {},
	"Transfer-Encoding":   {},
	"Upgrade":             {},
}

func stripHopHeaders(h http.Header) {
	for k := range hopHeaders {
		h.Del(k)
	}
	if c := h.Get("Connection"); c != "" {
		for _, f := range strings.Split(c, ",") {
			h.Del(strings.TrimSpace(f))
		}
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		dst.Del(k)
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	parts := strings.SplitN(h, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(parts[1])
	if tok == "" {
		return "", false
	}
	return tok, true
}
