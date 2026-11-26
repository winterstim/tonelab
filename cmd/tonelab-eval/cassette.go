package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
)

const cassetteVersion = 1

type cassetteExchange struct {
	Turn         int             `json:"turn"`
	Request      json.RawMessage `json:"request,omitempty"`
	Status       int             `json:"status"`
	ResponseBody json.RawMessage `json:"response_body,omitempty"`
	RawBody      string          `json:"raw_body,omitempty"`
}

type cassetteScenario struct {
	ID        string             `json:"id"`
	Category  string             `json:"category,omitempty"`
	Mode      string             `json:"mode"`
	Model     string             `json:"model,omitempty"`
	Exchanges []cassetteExchange `json:"exchanges"`
}

type cassette struct {
	Version   int                `json:"version"`
	Model     string             `json:"model,omitempty"`
	Mode      string             `json:"mode,omitempty"`
	Scenarios []cassetteScenario `json:"scenarios"`
}

type scenarioKey struct {
	id   string
	mode string
}

type scenarioHook interface {
	begin(s scenario, mode string)
}

// recorder proxies OpenAI-compatible HTTP calls to targetBase and records each
// exchange grouped by scenario ID and mode.
type recorder struct {
	server     *httptest.Server
	client     *http.Client
	targetBase string
	model      string
	mode       string

	mu     sync.Mutex
	active scenarioKey
	order  []scenarioKey
	byKey  map[scenarioKey]*cassetteScenario
}

func newRecorder(targetBase, model, mode string) *recorder {
	rec := &recorder{
		client:     &http.Client{Timeout: 130 * time.Second},
		targetBase: strings.TrimRight(targetBase, "/"),
		model:      model,
		mode:       mode,
		byKey:      map[scenarioKey]*cassetteScenario{},
	}
	rec.server = httptest.NewServer(http.HandlerFunc(rec.handle))
	return rec
}

func (r *recorder) BaseURL() string { return r.server.URL }

func (r *recorder) Close() { r.server.Close() }

func (r *recorder) begin(s scenario, mode string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := scenarioKey{id: s.ID, mode: mode}
	r.active = key
	if existing, ok := r.byKey[key]; ok {
		existing.Exchanges = nil
		return
	}
	r.order = append(r.order, key)
	r.byKey[key] = &cassetteScenario{
		ID:       s.ID,
		Category: s.Category,
		Mode:     mode,
		Model:    r.model,
	}
}

func (r *recorder) handle(w http.ResponseWriter, req *http.Request) {
	reqBody, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":{"message":%q}}`, err.Error()), http.StatusBadRequest)
		return
	}

	upstreamURL := r.targetBase + req.URL.Path
	if req.URL.RawQuery != "" {
		upstreamURL += "?" + req.URL.RawQuery
	}
	outReq, err := http.NewRequestWithContext(req.Context(), req.Method, upstreamURL, bytes.NewReader(reqBody)) // #nosec G704 -- The recording proxy uses the endpoint explicitly selected by the local eval operator.
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":{"message":%q}}`, err.Error()), http.StatusBadGateway)
		return
	}
	for k, vals := range req.Header {
		if strings.EqualFold(k, "Host") || strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vals {
			outReq.Header.Add(k, v)
		}
	}

	resp, err := r.client.Do(outReq) // #nosec G704 -- The recording proxy uses the endpoint explicitly selected by the local eval operator.
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":{"message":%q}}`, err.Error()), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":{"message":%q}}`, err.Error()), http.StatusBadGateway)
		return
	}

	r.recordExchange(reqBody, resp.StatusCode, respBody)

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody) //nolint:errcheck // The exchange has already been recorded if the caller disconnected.
}

func (r *recorder) recordExchange(reqBody []byte, status int, respBody []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sc := r.byKey[r.active]
	if sc == nil {
		return
	}
	ex := cassetteExchange{
		Turn:   len(sc.Exchanges) + 1,
		Status: status,
	}
	if len(reqBody) > 0 && json.Valid(reqBody) {
		ex.Request = json.RawMessage(bytes.Clone(reqBody))
	}
	if len(respBody) > 0 && json.Valid(respBody) {
		ex.ResponseBody = json.RawMessage(bytes.Clone(respBody))
	} else if len(respBody) > 0 {
		ex.RawBody = string(respBody)
	}
	sc.Exchanges = append(sc.Exchanges, ex)
}

func (r *recorder) write(path string) error {
	r.mu.Lock()
	c := cassette{
		Version:   cassetteVersion,
		Model:     r.model,
		Mode:      r.mode,
		Scenarios: make([]cassetteScenario, 0, len(r.order)),
	}
	for _, key := range r.order {
		c.Scenarios = append(c.Scenarios, *r.byKey[key])
	}
	r.mu.Unlock()

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// replayer serves recorded OpenAI-compatible HTTP exchanges per scenario and mode.
type replayer struct {
	server *httptest.Server
	data   cassette
	byKey  map[scenarioKey][]cassetteExchange

	mu        sync.Mutex
	active    scenarioKey
	cursors   map[scenarioKey]int
	exhausted map[scenarioKey]bool
}

func newReplayer(path string) (*replayer, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- The cassette path is supplied by the local eval operator.
	if err != nil {
		return nil, err
	}
	var c cassette
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("replay: invalid cassette %s: %w", path, err)
	}
	if len(c.Scenarios) == 0 {
		return nil, fmt.Errorf("replay: cassette %s contains no scenarios", path)
	}
	byKey := make(map[scenarioKey][]cassetteExchange, len(c.Scenarios))
	for _, sc := range c.Scenarios {
		if sc.ID == "" {
			return nil, fmt.Errorf("replay: cassette %s has scenario with empty id", path)
		}
		mode := sc.Mode
		if mode == "" {
			mode = agent.ModeTools
		}
		key := scenarioKey{id: sc.ID, mode: mode}
		if _, dup := byKey[key]; dup {
			return nil, fmt.Errorf("replay: cassette %s has duplicate scenario %q (%s)", path, sc.ID, mode)
		}
		byKey[key] = sc.Exchanges
	}
	rep := &replayer{
		data:      c,
		byKey:     byKey,
		cursors:   map[scenarioKey]int{},
		exhausted: map[scenarioKey]bool{},
	}
	rep.server = httptest.NewServer(http.HandlerFunc(rep.handle))
	return rep, nil
}

func (p *replayer) BaseURL() string { return p.server.URL }

func (p *replayer) Close() { p.server.Close() }

func (p *replayer) has(id, mode string) bool {
	_, ok := p.byKey[scenarioKey{id: id, mode: mode}]
	return ok
}

func (p *replayer) begin(s scenario, mode string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := scenarioKey{id: s.ID, mode: mode}
	p.active = key
	p.cursors[key] = 0
}

func (p *replayer) handle(w http.ResponseWriter, req *http.Request) {
	if _, err := io.Copy(io.Discard, req.Body); err != nil {
		http.Error(w, "incomplete replay request", http.StatusBadRequest)
		return
	}

	p.mu.Lock()
	key := p.active
	exchanges := p.byKey[key]
	idx := p.cursors[key]
	if idx >= len(exchanges) {
		p.exhausted[key] = true
		p.mu.Unlock()
		http.Error(w, fmt.Sprintf(`{"error":{"message":"replay: no remaining turns for scenario %s (%s)","type":"replay_error"}}`, key.id, key.mode), http.StatusInternalServerError)
		return
	}
	ex := exchanges[idx]
	p.cursors[key] = idx + 1
	p.mu.Unlock()

	status := ex.Status
	if status == 0 {
		status = http.StatusOK
	}
	if len(ex.ResponseBody) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(ex.ResponseBody) //nolint:errcheck // The replay client may disconnect after reading the status.
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(ex.RawBody)) //nolint:errcheck // The replay client may disconnect after reading the status.
}

func (p *replayer) verify() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.exhausted) == 0 {
		return nil
	}
	missing := make([]string, 0, len(p.exhausted))
	for k := range p.exhausted {
		missing = append(missing, fmt.Sprintf("%s (%s)", k.id, k.mode))
	}
	sort.Strings(missing)
	return errors.New("replay: missing recorded turns for: " + strings.Join(missing, ", "))
}

func filterForReplay(ss []scenario, mode string, rep *replayer, stderr io.Writer) ([]scenario, error) {
	kept := make([]scenario, 0, len(ss))
	for _, s := range ss {
		if rep.has(s.ID, mode) {
			kept = append(kept, s)
		}
	}
	skipped := len(ss) - len(kept)
	if skipped > 0 {
		writeEvalProgress(stderr, "replay: skipping %d scenario(s) (%s mode) not present in cassette\n", skipped, mode)
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("replay: no matching scenarios in cassette for mode %q", mode)
	}
	return kept, nil
}
