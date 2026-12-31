package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bqbot/internal/driver"
	"bqbot/internal/harness"
	"bqbot/internal/remote"
	"bqbot/internal/store"
	"bqbot/web"
)

func TestPairedClientsShareWorkspace(t *testing.T) {
	server, api, _ := newTestService(t, &driver.Echo{})
	allowed := mustSave(t, api, "allowed")
	other := mustSave(t, api, "other")
	thread, err := server.h.CreateThread(other.ID, "private")
	if err != nil {
		t.Fatal(err)
	}
	room := store.Room{ID: "team", Name: "Team", Members: []string{allowed.ID}, LeadID: allowed.ID}
	if err := api.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	g, err := remote.Listen(remoteBackend{api, server}, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	var cookie *http.Cookie
	var token string
	call := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest(method, "https://chat.example"+path, bytes.NewReader(data))
		req.Header.Set("Origin", "https://chat.example")
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	// The hosted client runs the very same JS modules as the desktop / mobile assets.
	for _, name := range []string{"start.js", "client.js", "app.js", "turn-status.js", "webview-compat.js"} {
		script, err := fs.ReadFile(web.Assets, name)
		if err != nil || !bytes.Equal(call("GET", "/"+name, nil, 200).Body.Bytes(), script) {
			t.Fatalf("missing or different hosted module %s", name)
		}
	}
	call("GET", "/api/directory", nil, 401)
	pair := func(native bool) {
		t.Helper()
		code, err := g.PairCode()
		if err != nil {
			t.Fatal(err)
		}
		w := call("POST", "/pair", map[string]any{"code": code, "native": native}, 200)
		if native {
			var v map[string]string
			if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v["device_token"]) != 64 {
				t.Fatal("native session missing")
			}
			token = v["device_token"]
			cookie = nil
		} else {
			cookie = w.Result().Cookies()[0]
			token = ""
			if strings.Contains(w.Body.String(), "device_token") {
				t.Fatal("browser session exposed in body")
			}
		}
	}
	call("GET", "/api/partner-config?bot="+other.ID, nil, 401)
	call("GET", "/api/computers", nil, 401)
	pair(false)
	dir := call("GET", "/api/directory", nil, 200).Body.String()
	if strings.Contains(dir, thread.ID) {
		t.Fatal("internal task visible in directory")
	}
	for _, want := range []string{allowed.ID, other.ID, room.Name} {
		if !strings.Contains(dir, want) {
			t.Fatalf("missing %q from browser directory", want)
		}
	}
	call("GET", "/api/providers", nil, 200)
	call("POST", "/api/messages?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, map[string]string{"text": "shared history"}, 200)
	pair(true)
	computer := store.ComputerConfig{BotID: other.ID, Provider: "workspace", Enabled: true, URL: "https://private.invalid/mcp", TokenEnv: "PRIVATE_WORKSPACE"}
	if err := server.h.Store.SaveComputer(computer); err != nil {
		t.Fatal(err)
	}
	overview := call("GET", "/api/computers", nil, 200).Body.String()
	for _, want := range []string{other.ID, `"provider":"workspace"`, `"enabled":true`, `"permissions"`} {
		if !strings.Contains(overview, want) {
			t.Fatalf("missing %q from computer overview", want)
		}
	}
	for _, private := range []string{computer.URL, computer.TokenEnv, "host_consent", "error"} {
		if strings.Contains(overview, private) {
			t.Fatal("computer overview exposed private configuration")
		}
	}
	call("POST", "/api/computers", computer, 404)
	call("POST", "/api/computers/"+other.ID+"/action", nil, 404)
	// Only the local desktop service can issue a control code. Make the test
	// workspace deliberately offline so a valid grant cannot perform real input.
	t.Setenv(computer.TokenEnv, "")
	server.remoteMu.Lock()
	server.remote = g
	server.remoteMu.Unlock()
	shot := map[string]any{"bot_id": other.ID, "action": map[string]string{"kind": "screenshot"}}
	call("POST", "/v1/remote/phone-control", map[string]string{"bot_id": other.ID}, 404)
	call("POST", "/api/computer-action", shot, 403)
	code, err := api.PhoneControl(other.ID)
	if err != nil || len(code) != 8 {
		t.Fatal("desktop could not issue a control code", err)
	}
	shot["code"] = code
	call("POST", "/api/computer-action", shot, 502)
	delete(shot, "code")
	if _, err := api.PhoneControl(""); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/computer-action", shot, 403)
	var config remote.PartnerConfig
	configPath := "/api/partner-config?bot=" + other.ID
	if err := json.Unmarshal(call("GET", configPath, nil, 200).Body.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	if config.Profile.Name != other.Name || len(config.Engines) == 0 || config.Revision == "" {
		t.Fatal("incomplete partner configuration")
	}
	config.Profile.Name = "Mobile name"
	config.Profile.Persona = "Test role"
	update := map[string]any{"revision": config.Revision, "profile": config.Profile}
	call("POST", configPath, update, 200)
	changed, err := server.h.Bot(other.ID)
	if err != nil || changed.Name != config.Profile.Name || changed.Persona != config.Profile.Persona {
		t.Fatal("profile was not saved", err)
	}
	call("POST", configPath, update, 400)
	call("POST", "/api/partner-config?bot=missing", update, 400)
	if strings.Contains(call("GET", "/api/directory", nil, 200).Body.String(), config.Profile.Persona) {
		t.Fatal("directory leaked persona")
	}
	got := call("GET", "/api/conversation?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, nil, 200)
	if !strings.Contains(got.Body.String(), "shared history") {
		t.Fatal("native client did not see the browser message")
	}
	call("POST", "/api/messages?scope=thread&id="+thread.ID+"&bot="+allowed.ID, map[string]string{"text": "wrong thread"}, 403)
	call("POST", "/api/messages?scope=room&id=team", map[string]string{"text": "shared room"}, 200)
	call("POST", "/api/threads", map[string]string{"bot": allowed.ID, "title": "New"}, 404)
	key := "paired-provider-fixture"
	provider := store.ProviderChange{Action: "save", Name: "test provider", Preset: "custom", Protocol: driver.Responses, BaseURL: "https://example.invalid/v1", Model: "test", APIKey: &key}
	saved := call("POST", "/api/providers", provider, 200)
	if strings.Contains(saved.Body.String(), key) || !strings.Contains(saved.Body.String(), `"has_key":true`) {
		t.Fatal("provider key not write-only")
	}
	call("GET", "/api/providers", nil, 200)
	file := driver.Attachment{Name: "note.md", MIME: driver.FileMIME, Data: "IyBOb3Rl"}
	call("POST", "/api/messages?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, harness.ChatInput{Attachments: []driver.Attachment{file}}, 200)
	histogram := call("GET", "/api/conversation?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, nil, 200)
	if !strings.Contains(histogram.Body.String(), "note.md") || histogram.Header().Get("ETag") == "" {
		t.Fatal("missing file or revision")
	}

	future := mustSave(t, api, "future")
	roomResult := call("POST", "/api/rooms", map[string]any{"name": "Future room", "members": []string{future.ID}, "lead_id": future.ID}, 200)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(roomResult.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatal("room was not created", err)
	}
	dir = call("GET", "/api/directory", nil, 200).Body.String()
	for _, want := range []string{allowed.ID, other.ID, room.ID, future.ID, created.ID, `"workspace":true`, `"providers":true`, `"can_create":true`} {
		if !strings.Contains(dir, want) {
			t.Fatalf("missing %q from workspace directory", want)
		}
	}
	call("GET", "/api/providers", nil, 200)
	call("GET", "/api/conversation?scope=thread&id="+thread.ID+"&bot="+other.ID, nil, 403)
	call("GET", "/api/conversation?scope=thread&id="+thread.ID+"&bot="+future.ID, nil, 403)
	call("GET", "/api/conversation?scope=thread&id="+thread.ID+"&bot="+thread.ID, nil, 403)
	call("GET", "/api/conversation?scope=room&id=missing", nil, 403)
	call("GET", "/api/conversation?scope=room&id="+created.ID, nil, 200)
	call("POST", "/api/threads", map[string]string{"bot": future.ID, "title": "Future thread"}, 404)
	call("POST", "/api/messages?scope=thread&id="+future.ID+"&bot="+future.ID, map[string]string{"text": "workspace hello"}, 200)
	call("GET", "/v1/remote", nil, 404)

	g.Revoke()
	call("GET", "/api/directory", nil, 401)
}

type steppedStreamDriver struct {
	started chan struct{}
	chunks  chan string
	finish  chan struct{}
}

func (d *steppedStreamDriver) Name() string   { return "echo" }
func (d *steppedStreamDriver) Binary() string { return "" }
func (d *steppedStreamDriver) Run(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
	emit(driver.Event{Kind: driver.EvSession, Cursor: "step-1"})
	select {
	case d.started <- struct{}{}:
	default:
	}
	emit(driver.Event{Kind: driver.EvTool, ToolID: "t1", Text: "secret_tool"})
	emit(driver.Event{Kind: driver.EvToolResult, ToolID: "t1", Text: "secret_tool", Status: driver.ToolCompleted, Output: "private_tool_output"})
	for chunk := range d.chunks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		emit(driver.Event{Kind: driver.EvText, Text: chunk})
	}
	<-d.finish
	return nil
}

type sseFrame struct {
	event string
	data  string
}

func readSSEFrames(t *testing.T, r *bufio.Scanner) <-chan sseFrame {
	t.Helper()
	out := make(chan sseFrame, 32)
	go func() {
		defer close(out)
		var eventName string
		var dataLines []string
		for r.Scan() {
			line := strings.TrimSuffix(r.Text(), "\r")
			if line == "" {
				if len(dataLines) > 0 {
					out <- sseFrame{event: eventName, data: strings.Join(dataLines, "\n")}
				}
				eventName = ""
				dataLines = nil
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				eventName = value
			case "data":
				dataLines = append(dataLines, value)
			}
		}
	}()
	return out
}

func TestPairedClientsConversationSSEStreaming(t *testing.T) {
	drv := &steppedStreamDriver{
		started: make(chan struct{}, 1),
		chunks:  make(chan string, 8),
		finish:  make(chan struct{}),
	}
	server, api, _ := newTestService(t, drv)
	bot := mustSave(t, api, "streamer")
	privateThread, err := server.h.CreateThread(bot.ID, "private-subthread")
	if err != nil {
		t.Fatal(err)
	}
	g, err := remote.Listen(remoteBackend{api, server}, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()

	// Serve Gateway over a real TLS server with HTTP/2 enabled and a short WriteTimeout
	// to confirm ResponseController.SetWriteDeadline keeps SSE alive past WriteTimeout.
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "chat.example"
		g.ServeHTTP(w, r)
	}))
	ts.EnableHTTP2 = true
	ts.Config.WriteTimeout = 150 * time.Millisecond
	ts.StartTLS()
	defer ts.Close()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			ForceAttemptHTTP2: true,
		},
	}

	pair := func() string {
		t.Helper()
		code, err := g.PairCode()
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("POST", ts.URL+"/pair", strings.NewReader(`{"code":"`+code+`","native":true}`))
		req.Header.Set("Origin", "https://chat.example")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body struct {
			Token string `json:"device_token"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || len(body.Token) != 64 {
			t.Fatalf("pair failed: status=%d err=%v", resp.StatusCode, err)
		}
		return body.Token
	}

	token := pair()

	// Unauthenticated and private sub-thread access must be rejected.
	unauthReq, _ := http.NewRequest("GET", ts.URL+"/api/conversation/events?scope=thread&id="+bot.ID+"&bot="+bot.ID, nil)
	unauthReq.Header.Set("Origin", "https://chat.example")
	unauthResp, err := client.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated SSE status = %d, want 401", unauthResp.StatusCode)
	}

	privReq, _ := http.NewRequest("GET", ts.URL+"/api/conversation/events?scope=thread&id="+privateThread.ID+"&bot="+bot.ID, nil)
	privReq.Header.Set("Origin", "https://chat.example")
	privReq.Header.Set("Authorization", "Bearer "+token)
	privResp, err := client.Do(privReq)
	if err != nil {
		t.Fatal(err)
	}
	privResp.Body.Close()
	if privResp.StatusCode != http.StatusForbidden {
		t.Fatalf("private sub-thread SSE status = %d, want 403", privResp.StatusCode)
	}

	streamCtx, streamCancel := context.WithCancel(context.Background())
	defer streamCancel()
	sseReq, _ := http.NewRequestWithContext(streamCtx, "GET", ts.URL+"/api/conversation/events?scope=thread&id="+bot.ID+"&bot="+bot.ID, nil)
	sseReq.Header.Set("Origin", "https://chat.example")
	sseReq.Header.Set("Authorization", "Bearer "+token)
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.HasPrefix(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE response: status=%d ct=%q", sseResp.StatusCode, sseResp.Header.Get("Content-Type"))
	}

	frames := readSSEFrames(t, bufio.NewScanner(sseResp.Body))
	nextFrame := func() sseFrame {
		t.Helper()
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatal("SSE stream closed unexpectedly")
			}
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for SSE frame")
			return sseFrame{}
		}
	}

	// 1. Initial snapshot arrives immediately.
	first := nextFrame()
	if first.event != "snapshot" || !strings.Contains(first.data, `"id":"`+bot.ID+`"`) {
		t.Fatalf("unexpected initial frame: %+v", first)
	}

	// Wait past the 150ms WriteTimeout before sending a message to prove SetWriteDeadline cleared it over HTTP/2.
	time.Sleep(220 * time.Millisecond)

	// 2. Submit a message and verify live phases + deltas stream BEFORE the turn finishes,
	// without leaking private tool labels/outputs.
	sendReq, _ := http.NewRequest("POST", ts.URL+"/api/messages?scope=thread&id="+bot.ID+"&bot="+bot.ID, strings.NewReader(`{"text":"你好"}`))
	sendReq.Header.Set("Origin", "https://chat.example")
	sendReq.Header.Set("Content-Type", "application/json")
	sendReq.Header.Set("Authorization", "Bearer "+token)
	sendResp, err := client.Do(sendReq)
	if err != nil {
		t.Fatal(err)
	}
	sendResp.Body.Close()
	if sendResp.StatusCode != http.StatusOK {
		t.Fatalf("send status = %d", sendResp.StatusCode)
	}

	<-drv.started
	// Verify REST /api/conversation exposes status fields while keeping ETag stable for 304.
	restPath := ts.URL + "/api/conversation?scope=thread&id=" + bot.ID + "&bot=" + bot.ID
	restReq1, _ := http.NewRequest("GET", restPath, nil)
	restReq1.Header.Set("Origin", "https://chat.example")
	restReq1.Header.Set("Authorization", "Bearer "+token)
	restResp1, err := client.Do(restReq1)
	if err != nil {
		t.Fatal(err)
	}
	var restView struct {
		Busy        bool      `json:"busy"`
		Phase       string    `json:"phase"`
		ActiveSince time.Time `json:"active_since"`
		ElapsedMs   *int64    `json:"elapsed_ms"`
	}
	if err := json.NewDecoder(restResp1.Body).Decode(&restView); err != nil {
		restResp1.Body.Close()
		t.Fatal(err)
	}
	restETag := restResp1.Header.Get("ETag")
	restResp1.Body.Close()
	if !restView.Busy || restView.Phase == "" || restView.ActiveSince.IsZero() || restView.ElapsedMs == nil || restETag == "" {
		t.Fatalf("unexpected busy REST conversation view: %+v etag=%q", restView, restETag)
	}
	time.Sleep(15 * time.Millisecond)
	restReq2, _ := http.NewRequest("GET", restPath, nil)
	restReq2.Header.Set("Origin", "https://chat.example")
	restReq2.Header.Set("Authorization", "Bearer "+token)
	restReq2.Header.Set("If-None-Match", restETag)
	restResp2, err := client.Do(restReq2)
	if err != nil {
		t.Fatal(err)
	}
	restResp2.Body.Close()
	if restResp2.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on unchanged busy conversation, got %d", restResp2.StatusCode)
	}

	drv.chunks <- "流式"
	// Wait until we receive the first streamed text before pushing the second chunk.
	var accumulated strings.Builder
	var sawDelta bool
	seenPhases := map[string]bool{}
	var sawActiveSince bool
	var sawElapsedMs bool
	readUntilText := func(want string) {
		t.Helper()
		for accumulated.String() != want {
			f := nextFrame()
			if strings.Contains(f.data, "secret_tool") || strings.Contains(f.data, "private_tool_output") {
				t.Fatalf("SSE leaked private tool output: %s", f.data)
			}
			if f.event != "update" {
				continue
			}
			var u struct {
				Phase       string         `json:"phase"`
				ActiveSince time.Time      `json:"active_since"`
				ElapsedMs   *int64         `json:"elapsed_ms"`
				Reply       *store.Message `json:"reply"`
				ReplyID     string         `json:"reply_id"`
				ReplyDelta  string         `json:"reply_delta"`
			}
			if err := json.Unmarshal([]byte(f.data), &u); err != nil {
				t.Fatal(err)
			}
			if u.Phase != "" {
				seenPhases[u.Phase] = true
			}
			if !u.ActiveSince.IsZero() {
				sawActiveSince = true
			}
			if u.ElapsedMs != nil {
				sawElapsedMs = true
			}
			if u.Reply != nil {
				accumulated.Reset()
				accumulated.WriteString(u.Reply.Text)
			}
			if u.ReplyDelta != "" {
				sawDelta = true
				accumulated.WriteString(u.ReplyDelta)
			}
		}
	}
	readUntilText("流式")
	drv.chunks <- "输出"
	readUntilText("流式输出")
	if !sawDelta {
		t.Fatal("expected incremental reply_delta frames instead of resending full reply text")
	}
	if !seenPhases["tool"] || !seenPhases["thinking"] || !seenPhases["responding"] || !sawActiveSince || !sawElapsedMs {
		t.Fatalf("missing status metadata in SSE stream: phases=%v activeSince=%v elapsedMs=%v", seenPhases, sawActiveSince, sawElapsedMs)
	}

	// 3. Finishing the turn emits an authoritative final snapshot with busy=false.
	close(drv.chunks)
	close(drv.finish)
	for {
		f := nextFrame()
		if f.event == "snapshot" {
			var snap struct {
				Busy          bool            `json:"busy"`
				ActiveReplies []string        `json:"active_replies"`
				Messages      []store.Message `json:"messages"`
			}
			if err := json.Unmarshal([]byte(f.data), &snap); err != nil {
				t.Fatal(err)
			}
			if !snap.Busy && len(snap.ActiveReplies) == 0 && strings.Contains(f.data, "流式输出") {
				break
			}
		}
	}

	// 4. Revoking devices must immediately close the active SSE connection.
	if err := g.Revoke(); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-frames:
		if ok {
			// Drain any buffered frame, then expect close.
			select {
			case _, ok2 := <-frames:
				if ok2 {
					t.Fatal("expected SSE stream to close after Revoke")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("SSE stream stayed open after Revoke")
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SSE stream stayed open after Revoke")
	}
}

func TestPairedClientsBusyRoomMessagePreservesActiveStatus(t *testing.T) {
	drv := &steppedStreamDriver{
		started: make(chan struct{}, 4),
		chunks:  make(chan string, 8),
		finish:  make(chan struct{}),
	}
	server, api, _ := newTestService(t, drv)
	bot := mustSave(t, api, "member")
	room := store.Room{ID: "busy-room", Name: "Busy Room", Members: []string{bot.ID}, LeadID: bot.ID}
	if err := api.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	g, err := remote.Listen(remoteBackend{api, server}, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()

	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "chat.example"
		g.ServeHTTP(w, r)
	}))
	ts.StartTLS()
	defer ts.Close()

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	code, err := g.PairCode()
	if err != nil {
		t.Fatal(err)
	}
	pairReq, _ := http.NewRequest("POST", ts.URL+"/pair", strings.NewReader(`{"code":"`+code+`","native":true}`))
	pairReq.Header.Set("Origin", "https://chat.example")
	pairReq.Header.Set("Content-Type", "application/json")
	pairResp, err := client.Do(pairReq)
	if err != nil {
		t.Fatal(err)
	}
	var paired struct {
		Token string `json:"device_token"`
	}
	if err := json.NewDecoder(pairResp.Body).Decode(&paired); err != nil || len(paired.Token) != 64 {
		pairResp.Body.Close()
		t.Fatal("pair failed")
	}
	pairResp.Body.Close()

	streamCtx, streamCancel := context.WithCancel(context.Background())
	defer streamCancel()
	sseReq, _ := http.NewRequestWithContext(streamCtx, "GET", ts.URL+"/api/conversation/events?scope=room&id="+room.ID, nil)
	sseReq.Header.Set("Origin", "https://chat.example")
	sseReq.Header.Set("Authorization", "Bearer "+paired.Token)
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	frames := readSSEFrames(t, bufio.NewScanner(sseResp.Body))
	nextFrame := func() sseFrame {
		t.Helper()
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatal("SSE closed unexpectedly")
			}
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for SSE frame")
			return sseFrame{}
		}
	}
	if f := nextFrame(); f.event != "snapshot" {
		t.Fatalf("expected initial snapshot, got %+v", f)
	}

	postRoom := func(body string) string {
		t.Helper()
		req, _ := http.NewRequest("POST", ts.URL+"/api/messages?scope=room&id="+room.ID, strings.NewReader(body))
		req.Header.Set("Origin", "https://chat.example")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+paired.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("room send status = %d", resp.StatusCode)
		}
		var out struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.ID
	}

	postRoom(`{"text":"第一条"}`)
	<-drv.started
	drv.chunks <- "处理中"
	// Wait until the first reply is streaming over SSE.
	for {
		f := nextFrame()
		if f.event == "update" && strings.Contains(f.data, "处理中") {
			break
		}
	}

	// Send a second queued room message while the first reply is still active.
	secondID := postRoom(`{"text":"第二条","mode":"queue"}`)
	for {
		f := nextFrame()
		if f.event != "update" {
			continue
		}
		var u struct {
			Busy          bool           `json:"busy"`
			Running       int            `json:"running"`
			Phase         string         `json:"phase"`
			ActiveMembers []string       `json:"active_members"`
			ActiveSince   time.Time      `json:"active_since"`
			User          *store.Message `json:"user"`
		}
		if err := json.Unmarshal([]byte(f.data), &u); err != nil {
			t.Fatal(err)
		}
		if u.User != nil && u.User.ID == secondID {
			if !u.Busy || u.Running < 1 || u.Phase == "" || u.ActiveSince.IsZero() || len(u.ActiveMembers) != 1 || u.ActiveMembers[0] != bot.ID {
				t.Fatalf("busy room user update dropped live status: %s", f.data)
			}
			break
		}
	}

	close(drv.chunks)
	close(drv.finish)
}
