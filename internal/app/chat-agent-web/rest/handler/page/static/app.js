// The web chat page: login, conversation list, messages and the live socket. No framework, no
// build step: it talks only to /auth/*, /api/* and /api/events of this server.
"use strict";

const $ = (id) => document.getElementById(id);
const state = { user: "", conversations: [], current: "", messages: [], files: [], waitingNew: false, socket: null, backoff: 1000 };

// api calls the chat API; it answers the parsed JSON or throws with the server's message.
async function api(method, path, body) {
  const init = { method, credentials: "same-origin", headers: {} };
  if (body instanceof FormData) init.body = body;
  else if (body !== undefined) { init.body = JSON.stringify(body); init.headers["Content-Type"] = "application/json"; }
  const res = await fetch(path, init);
  if (res.status === 401) { showLogin(); throw new Error("not logged in"); }
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.detail || data.message || data.error || res.statusText);
  return data;
}

// escapeHTML makes text safe to put in the page.
function escapeHTML(text) {
  return text.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

// safeURL keeps only http(s) and same-site links.
function safeURL(url) {
  return /^(https?:\/\/|\/(?!\/))/i.test(url) ? url : "#";
}

// inline renders the inline markdown of one escaped line.
function inline(text) {
  const codes = [];
  text = text.replace(/`([^`]+)`/g, (_, code) => { codes.push(code); return "\u0000" + (codes.length - 1) + "\u0000"; });
  text = text
    .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, label, url) => `<a href="${safeURL(url)}" target="_blank" rel="noopener noreferrer">${label}</a>`)
    .replace(/(^|[\s(])(https?:\/\/[^\s<)]+)/g, (_, pre, url) => `${pre}<a href="${url}" target="_blank" rel="noopener noreferrer">${url}</a>`)
    .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
    .replace(/(^|[^*\w])\*([^*\n]+)\*(?!\w)/g, "$1<strong>$2</strong>")
    .replace(/(^|[^_\w])_([^_\n]+)_(?!\w)/g, "$1<em>$2</em>")
    .replace(/~~([^~]+)~~/g, "<del>$1</del>");
  return text.replace(/\u0000(\d+)\u0000/g, (_, i) => `<code>${codes[i]}</code>`);
}

// markdown renders the markdown of an answer; the HTML is escaped first.
function markdown(source) {
  const lines = escapeHTML(source || "").split("\n");
  const out = [];
  let paragraph = [];
  let list = null;
  const flush = () => {
    if (paragraph.length) out.push(`<p>${paragraph.map(inline).join("<br>")}</p>`);
    paragraph = [];
    if (list) { out.push(`<${list.tag}${list.start > 1 ? ` start="${list.start}"` : ""}>${list.items.map((i) => `<li>${inline(i)}</li>`).join("")}</${list.tag}>`); list = null; }
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (/^```/.test(line)) {
      flush();
      const code = [];
      for (i++; i < lines.length && !/^```/.test(lines[i]); i++) code.push(lines[i]);
      out.push(`<pre><code>${code.join("\n")}</code></pre>`);
      continue;
    }
    const heading = /^(#{1,6})\s+(.*)$/.exec(line);
    const bullet = /^\s*[-*+]\s+(.*)$/.exec(line);
    const numbered = /^\s*(\d+)[.)]\s+(.*)$/.exec(line);
    if (heading) { flush(); out.push(`<p><strong>${inline(heading[2])}</strong></p>`); }
    else if (bullet || numbered) {
      const tag = bullet ? "ul" : "ol";
      if (paragraph.length || (list && list.tag !== tag)) flush();
      if (!list) list = { tag, items: [], start: numbered ? Number(numbered[1]) : 1 };
      list.items.push(bullet ? bullet[1] : numbered[2]);
    } else if (line.trim() === "") flush();
    else { if (list) flush(); paragraph.push(line); }
  }
  flush();
  return out.join("");
}

function showLogin() {
  $("app").hidden = true;
  $("login").hidden = false;
  if (state.socket) { state.socket.onclose = null; state.socket.close(); state.socket = null; }
  loadMethods();
}

async function loadMethods() {
  const box = $("methods");
  box.textContent = "";
  $("password").hidden = true;
  const res = await fetch("/auth/methods", { credentials: "same-origin" }).catch(() => null);
  const data = res && res.ok ? await res.json() : { methods: [] };
  for (const method of data.methods || []) {
    if (method.form) {
      const form = $("password");
      form.hidden = false;
      form.dataset.url = method.url;
      continue;
    }
    const link = document.createElement("a");
    link.href = method.url + "?next=/";
    link.textContent = "Sign in with " + method.name;
    box.appendChild(link);
  }
  if (!data.methods || data.methods.length === 0) {
    box.textContent = "Sign in through your company's access (no login form is set up here).";
  }
}

async function passwordLogin(event) {
  event.preventDefault();
  const form = event.target;
  const body = new URLSearchParams(new FormData(form));
  body.set("next", "/");
  const res = await fetch(form.dataset.url, { method: "POST", body, credentials: "same-origin" }).catch(() => null);
  if (res && res.ok) { location.href = "/"; return; }
  const error = $("login-error");
  error.textContent = "Wrong email or password.";
  error.hidden = false;
}

async function start() {
  let me;
  try { me = await api("GET", "/api/me"); } catch { return; }
  state.user = me.user;
  $("who").textContent = me.user;
  $("login").hidden = true;
  $("app").hidden = false;
  await loadConversations();
  const wanted = location.hash.slice(1);
  if (wanted && state.conversations.some((c) => c.id === wanted)) await open(wanted);
  else renderMessages();
  connect();
}

async function loadConversations() {
  state.conversations = (await api("GET", "/api/conversations")) || [];
  renderConversations();
}

function renderConversations() {
  const list = $("conversations");
  list.textContent = "";
  for (const conv of state.conversations) {
    const item = document.createElement("li");
    item.textContent = conv.title;
    item.title = conv.title;
    if (conv.id === state.current) item.className = "active";
    item.addEventListener("click", () => { $("app").classList.remove("menu"); open(conv.id); });
    list.appendChild(item);
  }
}

async function open(id) {
  state.current = id;
  state.waitingNew = false;
  history.replaceState(null, "", id ? "#" + id : location.pathname);
  state.messages = id ? (await api("GET", `/api/conversations/${encodeURIComponent(id)}/messages`)) || [] : [];
  renderConversations();
  renderMessages();
}

function renderMessages() {
  const conv = state.conversations.find((c) => c.id === state.current);
  $("title").textContent = conv ? conv.title : "New conversation";
  $("delete").hidden = !conv;
  const box = $("messages");
  box.textContent = "";
  for (const message of state.messages) box.appendChild(renderMessage(message));
  box.scrollTop = box.scrollHeight;
}

function links(items, className) {
  const box = document.createElement("div");
  box.className = className;
  for (const link of items) {
    const a = document.createElement("a");
    a.href = safeURL(link.url);
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    a.textContent = link.label;
    box.appendChild(a);
  }
  return box;
}

function renderMessage(message) {
  const item = document.createElement("div");
  item.className = `message ${message.author}${message.pending ? " pending" : ""}`;
  item.id = "m-" + message.id;
  const body = document.createElement("div");
  body.className = "body";
  if (message.author === "agent") body.innerHTML = markdown(message.text);
  else body.textContent = message.text;
  item.appendChild(body);
  for (const url of message.images || []) {
    const img = document.createElement("img");
    img.src = safeURL(url);
    img.alt = "";
    img.loading = "lazy";
    item.appendChild(img);
  }
  if (message.files && message.files.length) item.appendChild(links(message.files, "links"));
  if (message.buttons && message.buttons.length) item.appendChild(links(message.buttons, "links"));
  return item;
}

function onMessage(message) {
  if (state.waitingNew && message.author === "user") { state.waitingNew = false; open(message.conversation); return; }
  if (message.conversation !== state.current) return;
  const index = state.messages.findIndex((m) => m.id === message.id);
  if (index >= 0) state.messages[index] = message; else state.messages.push(message);
  const box = $("messages");
  const old = document.getElementById("m-" + message.id);
  const atBottom = box.scrollHeight - box.scrollTop - box.clientHeight < 80;
  if (old) old.replaceWith(renderMessage(message)); else box.appendChild(renderMessage(message));
  if (atBottom || message.author === "user") box.scrollTop = box.scrollHeight;
}

function onConversation(conv) {
  state.conversations = [conv, ...state.conversations.filter((c) => c.id !== conv.id)];
  renderConversations();
  if (conv.id === state.current) $("title").textContent = conv.title;
}

function connect() {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  const socket = new WebSocket(`${scheme}//${location.host}/api/events`);
  state.socket = socket;
  socket.onopen = () => {
    const reconnected = state.backoff > 1000;
    state.backoff = 1000;
    $("status").textContent = "";
    if (reconnected) { loadConversations().then(() => state.current && open(state.current)).catch(() => {}); }
  };
  socket.onmessage = (event) => {
    const frame = JSON.parse(event.data);
    if (frame.type === "message" && frame.message) onMessage(frame.message);
    else if (frame.type === "conversation" && frame.conversation) onConversation(frame.conversation);
    else if (frame.type === "error") $("status").textContent = frame.error;
  };
  socket.onclose = (event) => {
    state.socket = null;
    if (event.code === 4401) { showLogin(); return; }
    $("status").textContent = "Reconnecting...";
    setTimeout(connect, state.backoff);
    state.backoff = Math.min(state.backoff * 2, 30000);
  };
}

function renderFiles() {
  const box = $("files");
  box.textContent = "";
  state.files.forEach((file, i) => {
    const chip = document.createElement("span");
    chip.textContent = file.name;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.textContent = "×";
    remove.setAttribute("aria-label", "Remove " + file.name);
    remove.addEventListener("click", () => { state.files.splice(i, 1); renderFiles(); });
    chip.appendChild(remove);
    box.appendChild(chip);
  });
}

async function attach(event) {
  for (const file of event.target.files) {
    const form = new FormData();
    form.append("file", file);
    try { state.files.push(await api("POST", "/api/uploads", form)); }
    catch (err) { $("status").textContent = `${file.name}: ${err.message}`; }
  }
  event.target.value = "";
  renderFiles();
}

async function send(event) {
  event.preventDefault();
  const text = $("text").value.trim();
  if (!text && state.files.length === 0) return;
  const frame = { type: "send", conversation: state.current, text, attachments: state.files.map((f) => f.id) };
  if (!state.current) state.waitingNew = true;
  $("text").value = "";
  state.files = [];
  renderFiles();
  resize();
  if (state.socket && state.socket.readyState === WebSocket.OPEN) { state.socket.send(JSON.stringify(frame)); return; }
  try { await api("POST", "/api/messages", frame); }
  catch (err) { $("status").textContent = err.message; state.waitingNew = false; }
}

async function remove() {
  if (!state.current || !confirm("Delete this conversation?")) return;
  await api("DELETE", `/api/conversations/${encodeURIComponent(state.current)}`);
  state.conversations = state.conversations.filter((c) => c.id !== state.current);
  await open("");
}

function resize() {
  const text = $("text");
  text.style.height = "auto";
  text.style.height = Math.min(text.scrollHeight, 200) + "px";
}

document.addEventListener("DOMContentLoaded", () => {
  $("password").addEventListener("submit", passwordLogin);
  $("composer").addEventListener("submit", send);
  $("text").addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) { event.preventDefault(); $("composer").requestSubmit(); }
  });
  $("text").addEventListener("input", resize);
  $("file").addEventListener("change", attach);
  $("new").addEventListener("click", () => { $("app").classList.remove("menu"); open(""); $("text").focus(); });
  $("delete").addEventListener("click", remove);
  $("menu").addEventListener("click", () => $("app").classList.toggle("menu"));
  start();
});
