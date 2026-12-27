// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only
//
// The page. It asks for the state once a second and shows it; everything it
// does is one POST. A card is only built anew when something other than its
// counters changed, so nothing moves under the mouse or loses what is typed.
"use strict";

const $ = (id) => document.getElementById(id);
const t = (text, args) => I18N.t(text, args);

let state = null;
const cards = new Map(); // id -> {node, key, live}

// el("div.card", {onclick: f}, child, "text")
function el(spec, props, ...children) {
  const [tag, ...classes] = spec.split(".");
  const node = document.createElement(tag);
  node.className = classes.join(" ");
  for (const [k, v] of Object.entries(props || {})) {
    if (k.startsWith("on") || k in node) node[k] = v;
    else node.setAttribute(k, v);
  }
  node.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false));
  return node;
}

// ---- talking to the program

async function call(name, body) {
  let resp;
  try {
    resp = await fetch("/api/" + name, body === undefined ? {} : {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
    });
  } catch {
    throw { msg: t("TunnelSwitch does not answer"), hint: t("Start it again, then this page opens anew."), gone: true };
  }
  if (resp.status === 403) throw { msg: t("This page belongs to an earlier start"), hint: t("Open it with the icon at the bottom right of the taskbar."), gone: true };
  const data = await resp.json().catch(() => null);
  if (!resp.ok) throw data || { msg: t("Something went wrong"), hint: "" };
  return data;
}

async function refresh() {
  const before = state;
  try {
    state = await call("state");
    $("offline").hidden = true;
  } catch (e) {
    if (before && before.update.busy) e = { msg: t("TunnelSwitch starts anew …"), hint: t("This takes a few seconds.") };
    fillError($("offline"), e);
    return;
  }
  if (before && before.version !== state.version) location.reload(); // the page of the new version
  I18N.use(state.language);
  paint();
}

// act runs an action of a button; the button waits meanwhile.
async function act(button, name, body) {
  if (button) button.disabled = true;
  try {
    const result = await call(name, body);
    await refresh();
    return { ok: true, result };
  } catch (e) {
    toast(e.msg + (e.hint ? "\n" + e.hint : ""), true);
    await refresh();
    return { ok: false };
  } finally {
    if (button) button.disabled = false;
  }
}

function fillError(box, e) {
  box.hidden = false;
  box.replaceChildren(el("p.msg", {}, e.msg), e.hint ? el("p.hint", {}, e.hint) : "");
}

let toastTimer = 0;
function toast(text, bad) {
  const box = $("toast");
  // An open dialog lies above the page, so the message goes into it.
  (document.querySelector("dialog[open]") || document.body).append(box);
  box.textContent = text;
  box.className = "toast" + (bad ? " bad" : "");
  box.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { box.hidden = true; }, bad ? 7000 : 2500);
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast(t("Copied: {text}", { text: text.length > 60 ? "…" : text }));
  } catch {
    toast(t("Copying did not work, mark the text and press Ctrl+C."), true);
  }
}

// ---- a new version

let updateHidden = ""; // "Later", until the page is opened anew

function paintUpdate(u) {
  const box = $("update");
  box.hidden = !u.busy && !u.problem && (!u.version || u.version === updateHidden);
  const key = JSON.stringify([u, state.language]);
  if (box.hidden || box.dataset.key === key) return;
  box.dataset.key = key;
  if (u.busy) {
    box.replaceChildren(el("p", {}, u.percent < 100 ? t("The new version is loaded: {n} %", { n: u.percent }) : t("TunnelSwitch starts anew …")));
    return;
  }
  const again = (e) => act(e.currentTarget, "update/install", {});
  box.replaceChildren(
    el("div", {},
      el("p.msg", {}, u.problem ? u.problem.msg : t("TunnelSwitch {version} is out", { version: u.version })),
      el("p.hint", {}, u.problem ? u.problem.hint : t("Tunnels that are on stop for a few seconds and come back."))),
    el("div.buttons", {},
      u.notes && el("a.button", { href: u.notes, target: "_blank", rel: "noreferrer" }, t("What is new?")),
      el("button.ghost", { onclick: () => { updateHidden = u.version; act(null, "update/look", {}); box.hidden = true; } }, t("Later")),
      el("button.primary", { onclick: again }, u.problem ? t("Try again") : t("Update now"))));
}

// ---- the list

function paint() {
  document.documentElement.lang = state.language;
  for (const n of document.querySelectorAll("[data-t]")) {
    const text = t(n.dataset.t);
    if (n.textContent !== text) n.textContent = text;
  }
  paintUpdate(state.update);
  const list = $("tunnels");
  if (!state.servers.length) {
    if (!list.querySelector(".empty") || list.dataset.lang !== state.language) list.replaceChildren(emptyCard());
    list.dataset.lang = state.language;
    cards.clear();
    return;
  }
  const seen = new Set();
  state.servers.forEach((s, i) => {
    seen.add(s.id);
    const { since, retry, up, down, open, ...rest } = s;
    const key = JSON.stringify([rest, state.language, state.browsers]);
    let c = cards.get(s.id);
    if (!c || c.key !== key) {
      const fresh = card(s);
      if (c) c.node.replaceWith(fresh.node);
      c = { ...fresh, key };
      cards.set(s.id, c);
    }
    c.live(s);
    if (list.children[i] !== c.node) list.insertBefore(c.node, list.children[i] || null);
  });
  for (const [id, c] of cards) {
    if (!seen.has(id)) { c.node.remove(); cards.delete(id); }
  }
  while (list.children.length > state.servers.length) list.lastChild.remove();
}

function emptyCard() {
  return el("div.card.empty", {},
    el("img", { src: "icon.png", alt: "" }),
    el("h1", {}, t("Use the internet from your server")),
    el("p", {}, t("Add a server you can reach with SSH and flick the switch. What it is good for:")),
    el("ul", {},
      el("li", {}, t("Sign in to web sites with the address of your server")),
      el("li", {}, t("Use its Remote Desktop without an open port on the internet")),
      el("li", {}, t("Open pages that only exist on the server or in its network")),
      el("li", {}, t("Browse safely in a foreign WLAN"))),
    el("div", {}, el("button.primary.big", { onclick: addServer }, t("Add server"))));
}

const stateTexts = () => ({
  off: t("Off"), connecting: t("Connecting …"), on: t("Connected"), waiting: t("Connecting again …"), error: t("Not connected"),
});

function card(s) {
  const running = s.state === "on" || s.state === "connecting" || s.state === "waiting";
  const address = "127.0.0.1:" + s.proxyPort;
  const stateLine = el("div.state." + s.state, {});
  const traffic = el("div.fact-value", {});
  const sw = el("button.switch." + s.state, {
    role: "switch", "aria-checked": String(running), "aria-label": t("Tunnel to {name}", { name: s.name }),
    onclick: () => act(sw, running ? "disconnect" : "connect", { id: s.id }),
  });

  const body = el("div.tunnel-body", {});
  if (s.problem) {
    const box = el("div." + (s.state === "waiting" ? "note" : "error-box"), { role: "alert" });
    fillError(box, s.problem);
    body.append(box);
  }
  if (s.ask === "password") body.append(askPassword(s));
  if (s.ask === "hostkey" || s.ask === "hostkeyChanged") body.append(askHostKey(s));
  if (s.state === "on") {
    body.append(el("div.facts", {},
      el("div.fact", {}, el("div.fact-label", {}, t("Address for the browser")),
        el("div.copyable", {}, el("span.fact-value.mono", {}, address), el("button.ghost.small", { onclick: () => copy(address) }, t("Copy")))),
      state.settings.checkIP && el("div.fact", {}, el("div.fact-label", {}, t("Web pages now see")), el("div.fact-value", {}, s.exitIP || "…")),
      el("div.fact", {}, el("div.fact-label", {}, t("Received and sent")), traffic)));
    body.append(browserRow(s));
  }
  if (s.forwards.length) {
    body.append(el("div", {}, s.forwards.map((f, i) => el("div.service", {},
      el("div.service-name", {}, el("b", {}, f.name), el("div.hint", {}, `127.0.0.1:${f.port} → ${f.target}`)),
      s.state === "on" && f.kind === "web" && el("a.primary.small", { href: `http://127.0.0.1:${f.port}/`, target: "_blank", rel: "noreferrer" }, t("Open")),
      s.state === "on" && f.kind === "rdp" && el("button.primary.small", { onclick: (e) => act(e.currentTarget, "forward", { id: s.id, index: i }) }, t("Open")),
      el("button.ghost.small", { onclick: () => copy("127.0.0.1:" + f.port) }, t("Copy"))))));
  }

  const node = el("section.card.tunnel", { "data-id": s.id },
    el("div.tunnel-head", {}, sw,
      el("div.tunnel-title", {}, el("h2", {}, s.name),
        el("div.muted", {}, `${s.host}:${s.port} · ` + (s.tunnelUser ? t("tunnel user") : s.user))),
      stateLine),
    body.childNodes.length ? body : "",
    el("div.foot", {},
      el("button.link", { onclick: () => editServer(s) }, t("Edit")),
      el("button.link", { onclick: () => editServer(s, true) }, t("Add service")),
      el("button.link", { onclick: () => changeLogin(s) }, t("Change login")),
      s.tunnelUser && el("button.link", { onclick: () => onlyHere(s) }, t("Sign out other computers")),
      el("button.link", { title: `ssh ${s.terminal}@${s.host}`, onclick: (e) => act(e.currentTarget, "terminal", { id: s.id }) }, t("Terminal")),
      el("button.link", { onclick: () => help(s) }, t("Enter the address")),
      el("button.link.danger-text", { onclick: () => removeServer(s) }, t("Remove"))));

  const live = (now) => {
    let text = stateTexts()[now.state];
    if (now.state === "on") text += " · " + duration(now.since);
    if (now.state === "waiting" && now.retry > 0) text = t("Next try in {n} s", { n: now.retry });
    if (stateLine.textContent !== text) stateLine.textContent = text;
    traffic.textContent = `↓ ${size(now.down)}  ↑ ${size(now.up)}`;
  };
  return { node, live };
}

function browserRow(s) {
  if (!state.browsers.length) return el("p.hint", {}, t("No known browser was found. Enter the address in yours by hand."));
  const last = state.browsers.find((b) => b.id === s.browser) || state.browsers[0];
  const pick = el("select", { "aria-label": t("Browser") },
    state.browsers.map((b) => el("option", { value: b.id, selected: b.id === last.id }, b.name)));
  return el("div", {},
    el("div.buttons", {},
      el("button.primary", { onclick: (e) => act(e.currentTarget, "browser", { id: s.id, browser: pick.value }) }, t("Open browser through the tunnel")), pick),
    el("span.hint", {}, t("A window of its own with its own logins. Your normal browser stays as it is.")));
}

function askPassword(s) {
  const pw = el("input", { type: "password", autocomplete: "off", required: true });
  const keep = el("input", { type: "checkbox" });
  return el("form.note", {
    onsubmit: (e) => { e.preventDefault(); act(e.submitter, "connect", { id: s.id, password: pw.value, remember: keep.checked }); },
  },
  field(t("Password of {user}", { user: s.user }), pw),
  check(keep, t("Save it, only this Windows account can read it")),
  el("button.primary", {}, t("Connect")));
}

function askHostKey(s) {
  const changed = s.ask === "hostkeyChanged";
  return el("div." + (changed ? "error-box" : "note"), {},
    el("p.msg", {}, changed ? t("The server shows another fingerprint than before") : t("Is this your server?")),
    el("p", {}, changed
      ? t("That is normal after the server was set up anew. Otherwise somebody may be in between: then do not go on.")
      : t("Compare the fingerprint once, then TunnelSwitch notices when another server answers.")),
    el("div.print", {}, s.askPrint), compareHint(s.askKey),
    el("button.ghost", { onclick: (e) => act(e.currentTarget, "trust", { id: s.id, key: s.askKey }) }, t("Yes, this is my server")));
}

function compareHint(key) {
  const kind = key.startsWith("ssh-ed25519") ? "ed25519" : key.startsWith("ecdsa") ? "ecdsa" : "rsa";
  return el("p.hint", {}, t("On the server you see it with:"), " ", el("code.selectable", {}, `ssh-keygen -lf /etc/ssh/ssh_host_${kind}_key.pub`));
}

// ---- dialogs

function field(label, input, hint) {
  return el("label.field", {}, el("span", {}, label), input, hint ? el("span.hint", {}, hint) : "");
}

function check(input, label) {
  input.type = "checkbox";
  return el("label.check", {}, input, el("span", {}, label));
}

// dialog opens a window over the page. build gets the content element, an
// error box and a function that closes it.
function dialog(title, build) {
  const box = el("div.error-box", { role: "alert", hidden: true });
  const content = el("div", {});
  const d = el("dialog", { "aria-label": title }, el("h2", {}, title), content);
  d.addEventListener("close", () => {
    const toastBox = $("toast");
    if (d.contains(toastBox)) document.body.append(toastBox);
    d.remove();
  });
  document.body.append(d);
  build(content, box, () => d.close());
  d.showModal();
  return d;
}

// form shows fields and a main button; submit may throw what call throws.
function form(content, box, close, children, buttonText, submit) {
  box.hidden = true;
  const go = el("button.primary", {}, buttonText);
  const f = el("form", {
    onsubmit: async (e) => {
      e.preventDefault();
      go.disabled = true;
      go.textContent = t("One moment …");
      box.hidden = true;
      try {
        await submit();
      } catch (err) {
        if (!err || !err.msg) throw err;
        fillError(box, err);
        box.scrollIntoView({ block: "nearest" });
      } finally {
        go.disabled = false;
        go.textContent = buttonText;
      }
    },
  }, children, box, el("div.dialog-buttons", {}, el("button.ghost", { type: "button", onclick: close }, t("Cancel")), go));
  content.replaceChildren(f);
  const first = f.querySelector("input:not([type=radio]):not([type=checkbox])");
  if (first) setTimeout(() => first.focus());
}

function addServer() {
  dialog(t("Add server"), (content, box, close) => {
    const address = el("input", { type: "text", required: true, autocomplete: "off", spellcheck: false, placeholder: "server.example.com" });
    const name = el("input", { type: "text", maxLength: 60, autocomplete: "off", placeholder: t("for example My server") });
    form(content, box, close, [
      field(t("Address"), address, t("Name or IP address. If SSH is not on port 22, add it: server.example.com:2222")),
      field(t("Name in the list"), name, t("You may leave it empty.")),
    ], t("Next"), async () => {
      const found = await call("probe", { address: address.value, port: 0 });
      confirmServer(content, box, close, name.value.trim(), found);
    });
  });
}

function confirmServer(content, box, close, name, found) {
  form(content, box, close, [
    el("p", {}, t("{address} answers. Is this your server?", { address: `${found.host}:${found.port}` })),
    el("div.print", {}, found.fingerprint),
    el("p", {}, t("Compare the fingerprint once, then TunnelSwitch notices when another server answers.")),
    compareHint(found.key),
  ], t("Yes, this is my server"), async () => {
    loginForm(content, box, close, found.user || "root", t("Add and connect"), async (login) => {
      const r = await call("server/add", { name, host: found.host, port: found.port, hostKey: found.key, login });
      return r;
    });
  });
}

// loginForm asks how to sign in and hands the choice to save.
function loginForm(content, box, close, user, buttonText, save) {
  const ways = [
    ["tunnelUser", t("Own tunnel user (recommended)"), t("Sign in once as root or with sudo. TunnelSwitch then makes a user on the server that may only tunnel, with a key instead of a password. Your login is not saved.")],
    ["login", t("Use an existing login, root too"), t("Nothing changes on the server. Whoever gets at the saved login gets everything it may do there.")],
    ["paste", t("Set up the tunnel user yourself"), t("You get the commands to paste on the server and type no password here.")],
  ];
  let way = "tunnelUser";
  const userInput = el("input", { type: "text", value: user, autocomplete: "off", spellcheck: false });
  const pw = el("input", { type: "password", autocomplete: "off" });
  const file = el("input", { type: "file" });
  const phrase = el("input", { type: "password", autocomplete: "off" });
  const keep = el("input", { type: "checkbox", checked: true });
  const keepRow = check(keep, t("Save the password, only this Windows account can read it"));
  const fields = el("div", {},
    field(t("User"), userInput), field(t("Password"), pw),
    el("details", {}, el("summary", {}, t("Sign in with a key file")),
      field(t("Private key"), file, t("The file ssh-keygen made, for example id_ed25519. With sudo the password is needed as well.")),
      field(t("Passphrase of the key"), phrase, t("Only if it has one."))),
    keepRow);
  const show = () => { fields.hidden = way === "paste"; keepRow.hidden = way !== "login"; };
  const choices = ways.map(([id, title, hint]) => el("label.choice", {},
    el("input", { type: "radio", name: "way", value: id, checked: id === way, onchange: () => { way = id; show(); } }),
    el("span", {}, el("b", {}, title), el("span.hint", {}, hint))));
  show();
  form(content, box, close, [...choices, fields], buttonText, async () => {
    const key = file.files.length && way !== "paste" ? await file.files[0].text() : "";
    const login = { way, remember: keep.checked, login: { user: userInput.value, password: pw.value, key, passphrase: phrase.value } };
    let r = await save(login);
    if (r.others) {
      const answer = await askOthers(r.others);
      if (!answer) return;
      r = await save({ ...login, others: answer });
    }
    if (r.script) {
      showScript(content, close, r);
      return;
    }
    close();
    await act(null, "connect", { id: r.id });
  });
}

// askOthers: the server has keys of TunnelSwitch already. Answers "remove",
// "keep" or, closed without a choice, nothing.
function askOthers(list) {
  return new Promise((done) => {
    let answer = "";
    const d = dialog(t("The server already has access keys of TunnelSwitch"), (content, _box, close) => {
      const choose = (what) => () => { answer = what; close(); };
      content.replaceChildren(
        el("ul", {}, list.map((k) => el("li", {}, k.computer
          ? t("from the computer {name}, set up on {date}", { name: k.computer, date: new Date(k.date + "T12:00").toLocaleDateString(state.language) })
          : t("from an earlier version, computer unknown")))),
        el("p", {}, t("If you delete them, only this computer can use the tunnel from now on. Nothing else on the server is touched.")),
        el("p.hint", {}, t("Keep them if you use TunnelSwitch on a second computer as well.")),
        el("div.dialog-buttons", {},
          el("button.ghost", { onclick: close }, t("Cancel")),
          el("button.ghost", { onclick: choose("keep") }, t("Keep them")),
          el("button.primary", { onclick: choose("remove"), autofocus: true }, t("Delete the old ones"))));
    });
    d.addEventListener("close", () => done(answer));
  });
}

function showScript(content, close, r) {
  content.replaceChildren(
    el("p", {}, t("Paste this into a terminal on the server. At the end it says TS:ok.")),
    el("pre.print", { tabIndex: 0 }, r.script),
    el("div.buttons", {}, el("button.ghost", { onclick: () => copy(r.script) }, t("Copy"))),
    el("div.dialog-buttons", {},
      el("button.ghost", { onclick: () => { close(); refresh(); } }, t("Later")),
      el("button.primary", { onclick: () => { close(); act(null, "connect", { id: r.id }); } }, t("Done, connect"))));
}

function changeLogin(s) {
  dialog(t("Change login of {name}", { name: s.name }), (content, box, close) => {
    loginForm(content, box, close, s.adminUser || (s.tunnelUser ? "root" : s.user), t("Save and connect"),
      (login) => call("server/login", { id: s.id, login }));
  });
}

function editServer(s, withService) {
  dialog(t("Edit {name}", { name: s.name }), (content, box, close) => {
    const name = el("input", { type: "text", value: s.name, maxLength: 60, required: true });
    const host = el("input", { type: "text", value: s.host, required: true, spellcheck: false });
    const port = el("input", { type: "number", value: s.port, min: 1, max: 65535, required: true });
    const proxy = el("input", { type: "number", value: s.proxyPort, min: 1, max: 65535, required: true });
    const start = el("input", { type: "checkbox", checked: s.connectOnStart });
    const rows = el("div", {});
    const services = [];
    let next = state.nextForward;
    const addRow = (f) => {
      const kind = el("select", {}, [["rdp", t("Remote Desktop")], ["web", t("Web page")], ["other", t("Other")]]
        .map(([v, label]) => el("option", { value: v, selected: v === f.kind }, label)));
      const n = el("input", { type: "text", value: f.name, maxLength: 60, required: true });
      const p = el("input", { type: "number", value: f.port, min: 1, max: 65535, required: true });
      const target = el("input", { type: "text", value: f.target, required: true, spellcheck: false });
      const read = () => ({ name: n.value, kind: kind.value, port: Number(p.value), target: target.value });
      const row = el("div.service-edit", {}, field(t("Name"), n), field(t("Kind"), kind), field(t("Port here"), p), field(t("Target"), target),
        el("button.ghost.small", { type: "button", title: t("Remove"), "aria-label": t("Remove"), onclick: () => { row.remove(); services.splice(services.indexOf(read), 1); } }, "✕"));
      // The usual target follows the kind until somebody typed another one.
      kind.onchange = () => {
        if (target.value === "127.0.0.1:3389" && kind.value === "web") target.value = "127.0.0.1:80";
        else if (target.value === "127.0.0.1:80" && kind.value === "rdp") target.value = "127.0.0.1:3389";
      };
      services.push(read);
      rows.append(row);
    };
    s.forwards.forEach(addRow);
    const fresh = () => addRow({ name: t("Remote Desktop"), kind: "rdp", port: next++, target: "127.0.0.1:3389" });
    if (withService) fresh();
    form(content, box, close, [
      field(t("Name in the list"), name),
      el("div.two", {}, field(t("Address"), host), field(t("SSH port"), port)),
      field(t("Port of the address for the browser"), proxy, t("It stays the same, so you only enter it once.")),
      check(start, t("Connect when TunnelSwitch starts")),
      el("h3", {}, t("Services")),
      el("p.hint", {}, t("Makes something the server can reach available on this computer, for example its Remote Desktop. 127.0.0.1 as the target is the server itself.")),
      rows,
      el("button.ghost.small", { type: "button", onclick: fresh }, t("Add service")),
    ], t("Save"), async () => {
      await call("server/edit", {
        id: s.id, name: name.value, host: host.value, port: Number(port.value), proxyPort: Number(proxy.value),
        connectOnStart: start.checked, forwards: services.map((read) => read()),
      });
      close();
      await refresh();
    });
    if (withService) setTimeout(() => rows.lastChild.scrollIntoView({ block: "center" }));
  });
}

// adminLogin is root or somebody with sudo, needed once and not saved.
function adminLogin(s) {
  const user = el("input", { type: "text", value: s.adminUser || "root", autocomplete: "off", spellcheck: false });
  const pw = el("input", { type: "password", autocomplete: "off" });
  const file = el("input", { type: "file" });
  const phrase = el("input", { type: "password", autocomplete: "off" });
  return {
    node: el("div", {}, field(t("User"), user), field(t("Password"), pw),
      field(t("Or a private key"), file), field(t("Passphrase of the key"), phrase, t("Only if it has one."))),
    read: async () => ({ user: user.value, password: pw.value, key: file.files.length ? await file.files[0].text() : "", passphrase: phrase.value }),
  };
}

// onlyHere gives this computer a new key and takes all others off the server.
function onlyHere(s) {
  dialog(t("Sign out other computers"), (content, box, close) => {
    const login = adminLogin(s);
    form(content, box, close, [
      el("p", {}, t("After that only this computer can use the tunnel to {name}. All other access keys TunnelSwitch made on the server are deleted, and their connections end.", { name: s.name })),
      el("p.hint", {}, t("For this, sign in once as root or with sudo. That login is not saved.")),
      login.node,
    ], t("Sign out"), async () => {
      await call("server/login", { id: s.id, login: { way: "tunnelUser", others: "remove", login: await login.read() } });
      close();
      toast(t("Only this computer has access now."));
      await act(null, "connect", { id: s.id });
    });
  });
}

function removeServer(s) {
  dialog(t("Remove {name}", { name: s.name }), (content, box, close) => {
    const clean = el("input", { type: "checkbox" });
    const login = adminLogin(s);
    login.node.hidden = true;
    clean.onchange = () => { login.node.hidden = !clean.checked; };
    form(content, box, close, [
      el("p", {}, t("The entry goes, with its saved login and the browser windows opened from here and their logins.")),
      s.tunnelUser && check(clean, t("Also remove the tunnel user from the server (needs root or sudo once more)")),
      s.tunnelUser && login.node,
    ], t("Remove"), async () => {
      if (clean.checked) {
        await call("server/clean", { id: s.id, login: await login.read() });
      } else {
        await call("server/remove", { id: s.id });
      }
      close();
      await refresh();
    });
  });
}

function settings() {
  dialog(t("Settings"), (content, box, close) => {
    const now = state.settings;
    const lang = el("select", {}, [["auto", t("Like Windows")], ["de", "Deutsch"], ["en", "English"]]
      .map(([v, label]) => el("option", { value: v, selected: v === now.language }, label)));
    const auto = el("input", { type: "checkbox", checked: now.autostart });
    const ip = el("input", { type: "checkbox", checked: now.checkIP });
    const notify = el("input", { type: "checkbox", checked: now.notify });
    const page = el("input", { type: "checkbox", checked: now.openPage });
    const look = el("input", { type: "checkbox", checked: now.lookForUpdates });
    const auto2 = el("input", { type: "checkbox", checked: now.autoUpdate });
    const alone = () => { auto2.disabled = !look.checked; };
    look.addEventListener("change", alone);
    alone();
    const lookNow = async (e) => {
      const { ok, result } = await act(e.currentTarget, "update/look", {});
      if (!ok) return;
      updateHidden = "";
      if (result.version) { close(); paint(); } else toast(t("You have the newest version."));
    };
    const before = async (e) => { if ((await act(e.currentTarget, "update/back", {})).ok) close(); };
    const choices = [["standard", t("Standard browser of Windows")], ...state.browsers.map((b) => [b.id, b.name]), ["own", t("None, I open it myself with a bookmark")]];
    if (!choices.some(([v]) => v === now.browser)) choices.unshift([now.browser, now.browser]);
    const browser = el("select", {}, choices.map(([v, label]) => el("option", { value: v, selected: v === now.browser }, label)));
    const own = () => { page.disabled = browser.value === "own"; };
    browser.addEventListener("change", own);
    own();
    form(content, box, close, [
      field(t("Language"), lang),
      field(t("Browser for this page"), browser),
      el("p.hint", {}, el("code.selectable", {}, location.origin + "/"), " ", t("works as a bookmark in every browser on this computer.")),
      check(page, t("Open this page when TunnelSwitch starts")),
      check(auto, t("Start with Windows")),
      check(notify, t("Show a message when a tunnel connects or is lost")),
      check(ip, t("Show which address web pages see (asks checkip.amazonaws.com or api.ipify.org through the tunnel)")),
      check(look, t("Look for a new version once a day (asks GitHub)")),
      check(auto2, t("Install new versions by itself, while no tunnel is on")),
      el("div.buttons", {},
        el("button.link", { type: "button", onclick: lookNow }, t("Look for a new version now")),
        state.update.back && el("button.link", { type: "button", onclick: before }, t("Bring back the version before"))),
      el("p.hint.selectable", {}, `TunnelSwitch ${state.version} · ${t("Log")}: ${state.logFile}`),
    ], t("Save"), async () => {
      await call("settings", { language: lang.value, autostart: auto.checked, checkIP: ip.checked, notify: notify.checked, openPage: page.checked, browser: browser.value, lookForUpdates: look.checked, autoUpdate: look.checked && auto2.checked });
      close();
      await refresh();
    });
  });
}

function help(s) {
  const port = s ? s.proxyPort : state.servers.length ? state.servers[0].proxyPort : 1080;
  dialog(t("Enter the address"), (content, _box, close) => {
    content.replaceChildren(
      el("p", {}, t("The quickest way is the button “Open browser through the tunnel”: nothing to enter, nothing to undo. By hand it works like this:")),
      el("h3", {}, "Firefox"),
      el("ol", {},
        el("li", {}, t("Settings > General > Network Settings > Settings …")),
        el("li", {}, t("Manual proxy configuration. SOCKS Host: 127.0.0.1, Port: {port}, SOCKS v5. Leave the fields above empty.", { port })),
        el("li", {}, t("Tick “Proxy DNS when using SOCKS v5”."))),
      el("h3", {}, t("Chrome, Edge and others")),
      el("ol", {},
        el("li", {}, t("Windows Settings > Network & internet > Proxy > Manual proxy setup")),
        el("li", {}, t("Address: 127.0.0.1, Port: {port}, then Save.", { port }))),
      el("p.warn-box", {}, t("The Windows setting is for many programs at once. Switch it off again when you are done, or they get no internet.")),
      el("h3", {}, t("Other programs")),
      el("p", {}, t("Every program with a proxy setting can use it, for example yt-dlp:"), " ", el("code.selectable", {}, `yt-dlp --proxy socks5h://127.0.0.1:${port} …`)),
      el("p", {}, t("The address needs no password and only works on this computer. SOCKS5 and HTTP both work on the same port.")),
      el("div.dialog-buttons", {}, el("button.primary", { onclick: close }, t("Close"))));
  });
}

function quit() {
  const on = state && state.servers.some((s) => s.state === "on");
  dialog(t("Quit TunnelSwitch?"), (content, box, close) => {
    form(content, box, close, [el("p", {}, on ? t("The tunnels are disconnected.") : t("You can start it again at any time."))], t("Quit"), async () => {
      clearInterval(timer);
      await call("quit", {});
      close();
      $("tunnels").replaceChildren(el("div.card.empty", {}, el("h1", {}, t("TunnelSwitch has ended")), el("p", {}, t("You can close this page."))));
    });
  });
}

// ---- numbers

function size(n) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++; }
  return n.toLocaleString(state.language, { maximumFractionDigits: i > 1 ? 1 : 0 }) + " " + units[i];
}

function duration(s) {
  const h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60;
  if (h) return `${h} h ${m} min`;
  return m ? `${m} min` : `${s} s`;
}

// ---- start

let timer = 0;
if (typeof document !== "undefined" && $("add")) {
  $("add").onclick = addServer;
  $("help").onclick = () => help(null);
  $("settings").onclick = () => state && settings();
  $("quit").onclick = quit;
  refresh();
  timer = setInterval(() => { if (!document.hidden) refresh(); }, 1000);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
}
