"""Element-level operations on the workspace Chromium, over its loopback CDP socket."""
import base64
import hashlib
import json
import mimetypes
import os
import re
import stat
import time
from contextlib import contextmanager
from urllib.parse import urlsplit
from urllib.request import ProxyHandler, build_opener

CDP = "http://127.0.0.1:9222"
WORKSPACE = "/home/agent/workspace"


def tabs():
    http = build_opener(ProxyHandler({}))
    with http.open(CDP+"/json/list", timeout=3) as response:
        return [t for t in json.load(response) if t.get("type") == "page"]


class Page:
    def __init__(self, sock, target):
        self.target = target
        self.sock = sock
        self.seq = 0

    def call(self, method, params=None):
        self.seq += 1
        self.sock.send(json.dumps({"id":self.seq, "method":method, "params":params or {}}))
        while True:
            reply = json.loads(self.sock.recv())
            if reply.get("id") == self.seq:
                if "error" in reply:
                    raise ValueError(reply["error"].get("message", "CDP command failed"))
                return reply.get("result", {})

    def element(self, selector):
        result = self.call("Runtime.evaluate", {"expression":"document.querySelector("+json.dumps(selector)+")"})
        node = result.get("result", {}).get("objectId")
        if not node or result.get("exceptionDetails"):
            raise ValueError("页面已变化，请重新读取网页")
        return node

    def on(self, node, function, arg=None):
        result = self.call("Runtime.callFunctionOn", {"objectId":node, "functionDeclaration":function,
            "arguments":[{"value":arg}], "returnByValue":True})
        if result.get("exceptionDetails"):
            raise ValueError("页面已变化，请重新读取网页")
        return result["result"].get("value")

    def evaluate(self, source, argument=None):
        expression = "(" + source + ")(" + json.dumps(argument) + ")"
        result = self.call("Runtime.evaluate", {"expression":expression,"returnByValue":True})
        if result.get("exceptionDetails"):
            raise ValueError("Element is missing or the selector is invalid")
        return result["result"].get("value")


@contextmanager
def connect_tab(target):
    import websocket
    pages = tabs()
    page = next((t for t in pages if not target or t["id"] == target), None)
    if not page:
        raise ValueError("Unknown browser tab")
    url = page["webSocketDebuggerUrl"]
    if urlsplit(url).hostname not in ("localhost","127.0.0.1") or urlsplit(url).port != urlsplit(CDP).port:
        raise ValueError("Invalid CDP endpoint")
    sock = websocket.create_connection(url, timeout=5, suppress_origin=True)
    try:
        yield Page(sock, page["id"])
    finally:
        sock.close()


IDENTITY = r"""function identity(el) {
  const key = Symbol.for('bqbot.browser.control.ids');
  if (!window[key]) window[key] = new WeakMap();
  if (!window[key].has(el)) window[key].set(el, Array.from(crypto.getRandomValues(new Uint32Array(4))).join('.'));
  const row = el.closest('tr,[role="row"],li,[data-row-key],[data-row-id]');
  return [location.href, performance.timeOrigin, window[key].get(el), el.localName, el.type, el.id, el.name,
    el.getAttribute('role'), el.getAttribute('aria-label'), el.getAttribute('href'),
    el.labels?.[0]?.textContent?.trim().slice(0,200), el.innerText?.trim().slice(0,200),
    row?.id, row?.getAttribute('data-row-key'), row?.getAttribute('data-row-id'),
    row?.innerText?.trim().slice(0,1000), row?.rowIndex];
}"""
READ_PAGE = "() => {" + IDENTITY + r"""
  function selector(el) {
    if (el.id && document.querySelectorAll('#'+CSS.escape(el.id)).length === 1) return '#'+CSS.escape(el.id);
    const path = [];
    while (el && el.parentElement) {
      const peers = [...el.parentElement.children].filter(n => n.localName === el.localName);
      path.unshift(el.localName+':nth-of-type('+(peers.indexOf(el)+1)+')');
      el = el.parentElement;
    }
    return path.join('>');
  }
  function name(el) {
    const ids = (el.getAttribute('aria-labelledby') || '').split(/\s+/);
    const labelledBy = ids.map(id => document.getElementById(id)?.textContent || '').join(' ').trim();
    const label = el.labels?.[0]?.cloneNode(true);
    label?.querySelectorAll('select,input,textarea,button').forEach(control => control.remove());
    return (labelledBy || el.getAttribute('aria-label') || label?.textContent ||
      (el.tagName !== 'SELECT' && el.innerText) || el.placeholder || el.name || el.type || el.localName).trim().slice(0,100);
  }
  const items = [];
  let optionBudget = 180;
  for (const el of document.querySelectorAll('button,a[href],input,textarea,select,[role=button],[contenteditable=true]')) {
    if (!el.getClientRects().length && !(el.type === 'file' && !el.matches(':disabled'))) continue;
    const path = selector(el);
    if (path.length > 1024) continue;
    const item = {label:name(el), selector:path, identity:identity(el), kind:el.type || el.localName, disabled:el.matches(':disabled')};
    if (el.type === 'password' || /(?:^| )(one-time-code|current-password|new-password)(?: |$)/.test(el.autocomplete || ''))
      item.requiresTakeover = true;
    if (el instanceof HTMLSelectElement && !el.multiple) {
      item.options = [];
      for (const o of el.options) {
        if (item.options.length >= 60 || !optionBudget) break;
        if (o.value.length > 1024) continue;
        item.options.push({label:o.label.slice(0,120), value:o.value, selected:o.selected, disabled:o.matches(':disabled')});
        optionBudget--;
      }
      item.moreOptions = item.options.length < el.options.length;
    }
    items.push(item);
    if (items.length === 60) break;
  }
  return {url:location.href,title:document.title,items,text:(document.body?.innerText || '').slice(0,6000)};
}"""


# Keep selectors valid CSS for existing clients while binding a read result to its
# tab, document, control and row. Raw selectors remain usable by older callers.
STAMP = re.compile(r"/\*bq:([a-f0-9]{24})\*/$")


def stamp(target, identity):
    data = json.dumps([target, identity], ensure_ascii=True).encode()
    return hashlib.sha256(data).hexdigest()[:24]


PRIVATE_PARAMETER = re.compile(r"([?&#](?:access_token|id_token|refresh_token|code|state|session_state|password|otp|token)=)[^&#]*", re.I)

def display_url(url):
    return PRIVATE_PARAMETER.sub(r"\1[redacted]", url)

def read_page(page):
    result = page.evaluate(READ_PAGE)
    result["target"] = page.target
    result["url"] = display_url(result["url"])
    for item in result["items"]:
        key = stamp(page.target, item.pop("identity"))
        item["selector"] += "/*bq:" + key + "*/"
    result["items"] = [item for item in result["items"] if len(item["selector"]) <= 1024]
    return result


def resolve(page, selector):
    marker = STAMP.search(selector)
    node = page.element(selector[:marker.start()] if marker else selector)
    if marker:
        identity = page.on(node, "function(){" + IDENTITY + "return identity(this)}")
        if stamp(page.target, identity) != marker.group(1):
            raise ValueError("页面已变化，请重新读取网页")
    return node


@contextmanager
def workspace_file(name):
    parts = name.split("/")
    if any(part in ("", ".", "..") for part in parts) or "\\" in name:
        raise ValueError("请选择工作区中的普通文件")
    directory = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    parent = os.open(WORKSPACE, directory)
    try:
        for part in parts[:-1]:
            child = os.open(part, directory, dir_fd=parent)
            os.close(parent)
            parent = child
        with os.fdopen(os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent), "rb") as f:
            if not stat.S_ISREG(os.fstat(f.fileno()).st_mode):
                raise ValueError("请选择工作区中的普通文件")
            yield f
    finally:
        os.close(parent)


def upload(page, node, name):
    with workspace_file(name) as f:
        data = f.read((6 << 20) + 1)
    if len(data) > 6 << 20:
        raise ValueError("网页附件上限为 6 MiB")
    info = {"name":name.rsplit("/", 1)[-1], "mime":mimetypes.guess_type(name)[0] or "application/octet-stream",
            "bytes":base64.b64encode(data).decode()}
    # Give the input an in-memory File so even a later submit sees exactly the
    # authorized bytes; changing a symlink or workspace file cannot replace it.
    ok = page.on(node, """function(f) {
      if (!this.isConnected || this.type !== 'file' || this.matches(':disabled')) return false;
      const bytes = Uint8Array.from(atob(f.bytes), c => c.charCodeAt(0));
      const dt = new DataTransfer(); dt.items.add(new File([bytes], f.name, {type:f.mime}));
      this.files = dt.files;
      for (const event of ['input','change']) this.dispatchEvent(new Event(event,{bubbles:true}));
      return this.files?.[0]?.name === f.name && this.files[0].size === bytes.length;
    }""", info)
    return {"verified":bool(ok), "file":info["name"]}


def mutate(page, action, node):
    kind = action["kind"]
    if kind == "browser_upload":
        return upload(page, node, action["path"])
    if kind == "browser_select":
        result = page.on(node, """function(value) {
          if (!this.isConnected || !(this instanceof HTMLSelectElement) || this.multiple || this.matches(':disabled') || !this.getClientRects().length)
            return {error:'请选择可用的单选下拉框'};
          const matches = [...this.options].filter(o => o.value === value);
          if (matches.length !== 1 || matches[0].matches(':disabled')) return {error:'选项已变化，请重新读取网页'};
          const choice = matches[0];
          if (!choice.selected) {
            this.value = value;
            for (const event of ['input','change']) this.dispatchEvent(new Event(event,{bubbles:true}));
          }
          return {selected:choice.label.slice(0,120), verified:this.isConnected && this.value === value};
        }""", action["option"])
        if "error" in result:
            raise ValueError(result["error"])
        return result
    if kind == "browser_fill":
        if page.on(node, """function() { return this.type==='password' || /(?:^| )(one-time-code|current-password|new-password)(?: |$)/.test(this.autocomplete || ''); }"""):
            raise ValueError("此字段需由用户在网页内输入，请请求人工接管")
        if not page.on(node, """function() {
          if (!this.isConnected || this.matches(':disabled') || this.readOnly || this.type === 'file' ||
              !(this.isContentEditable || this.matches('input,textarea'))) return false;
          this.focus();
          if (this.select) this.select();
          else { const r=document.createRange(); r.selectNodeContents(this); const s=getSelection(); s.removeAllRanges(); s.addRange(r); }
          return document.activeElement === this;
        }"""):
            raise ValueError("此元素不可填写")
        value = action.get("text", "")
        if value:
            page.call("Input.insertText", {"text":value})
        else:
            for event in ("keyDown","keyUp"):
                page.call("Input.dispatchKeyEvent", {"type":event,"key":"Backspace","code":"Backspace","windowsVirtualKeyCode":8})
        # The actual input value, particularly passwords, stays in the browser.
        return {"verified":page.on(node, "function(v){return this.isConnected && (this.isContentEditable ? this.textContent : this.value) === v}", value)}
    pos = page.on(node, """function() {
      if (!this.isConnected || this.matches(':disabled')) return null;
      this.scrollIntoView({block:'center'});
      const r=this.getBoundingClientRect(), x=r.left+r.width/2, y=r.top+r.height/2;
      return this.contains(document.elementFromPoint(x,y)) ? {x,y} : null;
    }""")
    if not pos:
        raise ValueError("元素已失效、不可见或被遮挡，请重新读取网页")
    for event in ("mousePressed","mouseReleased"):
        page.call("Input.dispatchMouseEvent", {"type":event,"button":"left","clickCount":1,**pos})
    return {}


OBSERVE = """e => {
  const body = document.body?.innerText || '';
  const alerts = [...document.querySelectorAll('[role=alert], [aria-live=assertive]')].filter(n => n.getClientRects().length)
      .map(n => n.innerText?.trim()).filter(Boolean).slice(0,4);
  const invalid = [...document.querySelectorAll('input:user-invalid, select:user-invalid, textarea:user-invalid')]
      .slice(0,4).map(n => [n.labels?.[0]?.innerText || n.name, n.validationMessage].filter(Boolean).join(' '));
  const el = e?.kind === 'selector' ? document.querySelector(e.value) : null;
  const matched = e?.kind === 'text' ? body.includes(e.value) : e?.kind === 'url' ? location.href === e.value : !!el?.getClientRects().length;
  let evidence = '';
  if (matched && e.kind === 'text') {
    const i = body.indexOf(e.value);
    evidence = body.slice(Math.max(0,i-60),i+e.value.length+120);
  } else if (matched && el) {
    evidence = (el.innerText || el.getAttribute('aria-label') || el.localName).trim().slice(0,240);
  }
  return {url:location.href, documentTime:performance.timeOrigin, title:document.title, matched, evidence, alerts:alerts.concat(invalid).map(v=>v.slice(0,240)),
    text:body.trim().slice(0,600)};
}"""


def observe(page, expectation, result, before=None):
    deadline = time.monotonic() + ((expectation or {}).get("timeout_ms") or 4000)/1000
    state = {}
    # A receipt already visible before a click cannot confirm a new submission.
    already_matched = bool(before and before.get("matched"))
    while True:
        try:
            state = page.evaluate(OBSERVE, expectation)
        except (ValueError, OSError):
            # Navigation can destroy the old execution context after the click.
            state = {}
        if before and state and (not state.get("matched") or (state.get("url"),state.get("documentTime")) != (before.get("url"),before.get("documentTime"))):
            already_matched = False
        if (state.get("matched") and not already_matched) or not expectation or time.monotonic() >= deadline:
            break
        time.sleep(.12)
    if expectation:
        result["verified"] = bool(state.get("matched")) and not already_matched and result.get("verified", True)
        if already_matched:
            result["reason"] = "预期结果在操作前已存在"
    result["status"] = "verified" if result.get("verified") else ("unconfirmed" if expectation or not state or "verified" in result else "observed")
    state.pop("documentTime", None)
    if "url" in state:
        state["url"] = display_url(state["url"])
    result["observation"] = state
    return result


def browser(action):
    kind = action["kind"]
    if kind == "browser_tabs":
        return [{"id":t["id"], "title":t["title"], "url":display_url(t["url"])} for t in tabs()][:64]
    with connect_tab(action.get("target")) as page:
        if kind == "browser_read":
            return read_page(page)
        expect = action.get("expect")
        if expect and expect["kind"] == "selector":
            page.evaluate("s => !!document.querySelector(s)", expect["value"])
        if kind == "browser_open":
            url = action.get("url", "")
            parsed = urlsplit(url)
            if parsed.scheme not in ("http","https") or not parsed.hostname or parsed.username or parsed.password:
                raise ValueError("Only HTTP(S) pages without embedded credentials can be opened")
            result = page.call("Page.navigate", {"url":url})
            if result.get("errorText"):
                raise ValueError(result["errorText"])
            return observe(page, expect, {"url":display_url(url),"frame":result.get("frameId")})
        if kind == "browser_focus":
            page.call("Page.bringToFront")
            return {"target":page.target}
        node = resolve(page, action["selector"])
        before = page.evaluate(OBSERVE, expect) if expect and kind == "browser_click" else None
        result = mutate(page, action, node)
        return observe(page, expect, result, before)
