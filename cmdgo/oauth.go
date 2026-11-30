package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	callbackPortStart = 5959
	callbackPortCount = 10
	loginTimeout      = 10 * time.Minute
)

type loginSession struct {
	state       string
	callbackURL string
	signInURL   string
	server      *http.Server
	listener    net.Listener
	expires     time.Time
	apiKey      string
	userID      string
	userName    string
	keyName     string
	err         string
}

var loginMu sync.Mutex
var loginSessions = map[string]*loginSession{}

func bindLoginListener(state string) (*loginSession, error) {
	stopAllLogins()
	var listener net.Listener
	var port int
	var err error
	for p := callbackPortStart; p < callbackPortStart+callbackPortCount; p++ {
		listener, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			port = p
			break
		}
	}
	if listener == nil {
		return nil, errors.New("cannot bind the Command Code callback port")
	}
	session := &loginSession{
		state:       state,
		callbackURL: fmt.Sprintf("http://localhost:%d/callback", port),
		expires:     time.Now().Add(loginTimeout),
		listener:    listener,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", session.handleCallback)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	session.server = server
	loginMu.Lock()
	loginSessions[state] = session
	loginMu.Unlock()
	go func() { _ = server.Serve(listener) }()
	return session, nil
}

func (s *loginSession) handleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", commandCodeOrigin(r))
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Vary", "Origin")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, "invalid callback", http.StatusBadRequest)
		return
	}
	var payload struct {
		APIKey   string `json:"apiKey"`
		State    string `json:"state"`
		UserID   string `json:"userId"`
		UserName string `json:"userName"`
		KeyName  string `json:"keyName"`
		Error    string `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, "invalid callback body", http.StatusBadRequest)
		return
	}
	if payload.State != s.state {
		http.Error(w, "state mismatch", http.StatusForbidden)
		return
	}
	if strings.TrimSpace(payload.Error) != "" {
		message := strings.TrimSpace(payload.Error)
		loginMu.Lock()
		s.err = message
		loginMu.Unlock()
		http.Error(w, message, http.StatusBadRequest)
		return
	}
	key := strings.TrimSpace(payload.APIKey)
	if key == "" || strings.ContainsAny(key, "\r\n\t ") {
		const message = "callback did not carry a usable API key"
		loginMu.Lock()
		s.err = message
		loginMu.Unlock()
		http.Error(w, message, http.StatusBadRequest)
		return
	}
	loginMu.Lock()
	s.apiKey = key
	s.userID = strings.TrimSpace(payload.UserID)
	s.userName = strings.TrimSpace(payload.UserName)
	s.keyName = strings.TrimSpace(payload.KeyName)
	loginMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte("{\"ok\":true}"))
}

func commandCodeOrigin(r *http.Request) string {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if parsed, err := url.Parse(origin); err == nil {
		host := strings.ToLower(parsed.Hostname())
		if host == "commandcode.ai" || strings.HasSuffix(host, ".commandcode.ai") {
			return origin
		}
	}
	return getConfig().StudioBase
}

// snapshotLogin copies the session under the lock so polls never race the
// callback handler's writes.
func snapshotLogin(state string) (loginSession, bool) {
	loginMu.Lock()
	defer loginMu.Unlock()
	session, ok := loginSessions[state]
	if !ok {
		return loginSession{}, false
	}
	return *session, true
}

func stopLogin(state string) {
	loginMu.Lock()
	session := loginSessions[state]
	delete(loginSessions, state)
	loginMu.Unlock()
	if session != nil {
		_ = session.server.Close()
	}
}

func stopLoginListener() { stopAllLogins() }

func stopAllLogins() {
	loginMu.Lock()
	sessions := loginSessions
	loginSessions = map[string]*loginSession{}
	loginMu.Unlock()
	for _, session := range sessions {
		_ = session.server.Close()
	}
}

func urlQueryEscape(value string) string { return url.QueryEscape(value) }
