package service

import (
	"bqbot/internal/computer"
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Runs inside the existing opt-in, isolated Docker lifecycle test.
func checkWorkspaceBrowser(t *testing.T, api *Client, bot, container string) {
	t.Helper()
	const page = `<title>Workspace fixture</title><form onsubmit="event.preventDefault()">
    <input id="who" required><input type="password" id="password"><input autocomplete="one-time-code" id="otp"><button id="send">Submit</button></form><output id="result"></output>
    <ul><li>A <button onclick="document.title='wrong row'">Pick</button></li><li>B <button>Pick</button></li></ul>
    <button id="swap" onclick="const l=document.querySelector('ul');l.prepend(l.lastElementChild)">Reorder</button>
    <input id="file" type="file" hidden><a id="export" download="receipt.csv">Download</a>
    <script>
    let submits=0;
    document.querySelector('form').addEventListener('submit',()=>{submits++;setTimeout(()=>result.textContent='Receipt '+submits,180)});
    file.onchange=async()=>{result.textContent=await file.files[0].text()};
    document.querySelector('a').href=URL.createObjectURL(new Blob(['total\n42\n'],{type:'text/csv'}));
    </script>`
	put := exec.Command("docker", "exec", "-i", container, "sh", "-c", "mkdir -p /tmp/bqbot-fixture && cat > /tmp/bqbot-fixture/index.html")
	put.Stdin = strings.NewReader(page)
	if out, err := put.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s %v", out, err)
	}
	if out, err := exec.Command("docker", "exec", "-d", container, "python3", "-m", "http.server", "8962", "--bind", "127.0.0.1", "--directory", "/tmp/bqbot-fixture").CombinedOutput(); err != nil {
		t.Fatalf("fixture server: %s %v", out, err)
	}
	type observation struct {
		Status      string
		Verified    bool
		Observation struct {
			Alerts []string
			URL    string
		}
		Items []struct{ Selector, Label, Kind string }
	}
	call := func(a computer.Action) observation {
		t.Helper()
		out, err := api.ComputerAction(bot, ComputerRequest{Action: a, Confirmed: true})
		var obs observation
		if err != nil || json.Unmarshal([]byte(out.Text), &obs) != nil {
			t.Fatalf("%s: %v %s", a.Kind, err, out.Text)
		}
		return obs
	}
	expect := func(kind, value string, ms int) *computer.Expectation {
		return &computer.Expectation{Kind: kind, Value: value, TimeoutMS: ms}
	}
	const url = "http://127.0.0.1:8962/"
	if out := call(computer.Action{Kind: "browser_open", URL: url, Expect: expect("selector", "#who", 2500)}); !out.Verified {
		t.Fatal("navigation", out)
	}
	read := call(computer.Action{Kind: "browser_read"})
	selectors := map[string]string{}
	for _, v := range read.Items {
		if id, _, ok := strings.Cut(v.Selector, "/*"); ok {
			selectors[id] = v.Selector
		}
		if v.Label == "Pick" && selectors["first-row"] == "" {
			selectors["first-row"] = v.Selector
		}
	}
	click := func(id string, ex *computer.Expectation) observation {
		return call(computer.Action{Kind: "browser_click", Selector: selectors[id], Expect: ex})
	}
	if bad := click("#send", expect("text", "Receipt 1", 250)); bad.Status != "unconfirmed" || len(bad.Observation.Alerts) == 0 {
		t.Fatal("expected validation message", bad)
	}
	if out := click("#swap", nil); out.Status != "observed" || out.Observation.URL != url {
		t.Fatal("missing post-click observation", out)
	}
	for _, id := range []string{"#password", "#otp"} {
		_, err := api.ComputerAction(bot, ComputerRequest{Confirmed: true, Action: computer.Action{Kind: "browser_fill", Selector: selectors[id], Text: "fixture"}})
		if err == nil || !strings.Contains(err.Error(), "人工接管") {
			t.Fatal("sensitive field did not request takeover", err)
		}
	}
	if _, err := api.ComputerAction(bot, ComputerRequest{Confirmed: true, Action: computer.Action{Kind: "browser_click", Selector: selectors["first-row"]}}); err == nil || !strings.Contains(err.Error(), "重新读取") {
		t.Fatal("stale row accepted", err)
	}
	for _, v := range []string{"draft", "", "Ada"} {
		if out := call(computer.Action{Kind: "browser_fill", Selector: selectors["#who"], Text: v}); !out.Verified {
			t.Fatalf("fill %q: %+v", v, out)
		}
	}
	if out := click("#send", expect("text", "Receipt 1", 2200)); !out.Verified {
		t.Fatal("missing receipt", out)
	}
	if out := click("#send", expect("text", "Receipt 1", 450)); out.Status != "unconfirmed" {
		t.Fatal("reused earlier receipt", out)
	}
	if out := call(computer.Action{Kind: "browser_read"}); out.Items == nil {
		t.Fatal("missing controls")
	}
	ctx := context.Background()
	csv := []byte("items,qty\napple,3")
	if err := api.UploadWorkspaceFile(ctx, bot, "商品.csv", bytes.NewReader(csv), int64(len(csv))); err != nil {
		t.Fatal(err)
	}
	if out := call(computer.Action{Kind: "browser_upload", Selector: selectors["#file"], Path: "商品.csv", Expect: expect("text", "apple,3", 1800)}); !out.Verified {
		t.Fatal("upload failed", out)
	}
	click("#export", nil)
	end := time.Now().Add(4 * time.Second)
	for {
		var dst bytes.Buffer
		if err := api.DownloadWorkspaceFile(ctx, bot, "downloads/receipt.csv", &dst); err == nil {
			if dst.String() != "total\n42\n" {
				t.Fatalf("download content: %q", dst.Bytes())
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("Chromium download did not reach the workspace")
		}
		time.Sleep(80 * time.Millisecond)
	}
	result, err := api.WorkspaceDiagnostics(bot)
	if err != nil || result.Auth.State != "passed" || result.Screenshot.State != "passed" {
		t.Fatal(result, err)
	}
}
