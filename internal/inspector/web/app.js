"use strict";
const $ = s => document.querySelector(s);
const S = { hostSel: new Set(), hostCount: new Map(), map: new Map(), order: [], hosts: new Set(), types: new Set(), sel: null, match: null, q: "", tab: null, detail: null };

const esc = s => String(s ?? "").replace(/[&<>"']/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
const reEsc = s => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
function hl(text) {
  const t = String(text ?? "");
  if (!S.q) return esc(t);
  // Split on the raw text (odd pieces are the matches) and escape each piece: the query never matches inside an entity.
  return t.split(new RegExp("(" + reEsc(S.q) + ")", "gi")).map((x, i) => i % 2 ? `<mark>${esc(x)}</mark>` : esc(x)).join("");
}
function fmtBytes(n) {
  if (!n) return "–";
  if (n < 1024) return n + " B";
  if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
  return (n / 1048576).toFixed(2) + " MB";
}
const fmtMs = ms => ms < 1000 ? ms + " ms" : (ms / 1000).toFixed(2) + " s";
function pretty(s) {
  if (s == null || s === "") return "";
  try { return JSON.stringify(typeof s === "string" ? JSON.parse(s) : s, null, 2); } catch { return String(s); }
}
function statusCls(e) {
  if (e.error) return "sE";
  if (e.tunnel) return "sP";
  if (!e.status) return "sP";
  return "s" + String(e.status)[0];
}
function statusTxt(e) {
  if (e.tunnel) return e.error ? "ERR" : e.done ? "cerrado" : e.status ? "abierto" : "…";
  return e.error ? "ERR" : (e.status || "…");
}
function hostIn(f, host) {
  const h = host.replace(/:\d+$/, "").toLowerCase();
  return f.startsWith("*.") ? (h === f.slice(2) || h.endsWith(f.slice(1))) : h === f;
}

// Spanish hint for the raw Go error shown in the detail pane and the ERR tooltip ("" when unknown).
function explainError(msg) {
  const m = String(msg ?? "").toLowerCase();
  if (m.includes("connection refused")) return "No se pudo conectar: nadie escucha en ese host y puerto. ¿Está encendido el servidor?";
  if (m.includes("no such host")) return "No se encontró el dominio (DNS).";
  if (m.includes("timeout") || m.includes("deadline exceeded")) return "El servidor tardó demasiado en responder.";
  if (m.includes("certificate") || m.includes("x509")) return "El certificado del servidor no es válido. En QA o dev puedes arrancar con -insecure-upstream.";
  if (m.includes("respuesta cortada")) return "La respuesta se cortó antes de terminar.";
  return "";
}
// Tab a request opens on: GraphQL if any; otherwise Request when it sent a body, Response when it did not.
function defaultTab(e) {
  if (e.gql) return "gql";
  return e.reqSize > 0 || e.reqBody ? "req" : "resp";
}
// Text and tone of the interception-mode chip.
function modeLabel(all, filterN, excludeN) {
  const base = all ? "Interceptando: todos los sitios"
    : filterN ? `Interceptando: ${filterN} ${filterN === 1 ? "sitio" : "sitios"}` : "No se intercepta nada";
  return { text: base + (excludeN ? ` · ${excludeN} ${excludeN === 1 ? "excluido" : "excluidos"}` : ""), warn: !all && !filterN };
}

function connect() {
  const es = new EventSource("/api/events");
  const conn = (on) => { const c = $("#conn"); c.className = on ? "on" : "off"; c.textContent = on ? "● En vivo" : "● Sin conexión con el proxy, reintentando…"; };
  es.onopen = () => conn(true);
  es.onerror = () => conn(false);
  es.onmessage = ev => {
    const m = JSON.parse(ev.data);
    if (m.t === "reset") {
      S.map.clear(); S.order = []; S.hostCount.clear();
      for (const e of m.list) put(e, true);
    } else if (m.t === "add") {
      put(m.e, true);
      if (S.q) searchSoon();
    } else if (m.t === "update") {
      put(m.e, false);
      if (m.e.done) {
        if (S.sel === m.e.id) loadDetail(m.e.id, true);
        if (S.q) searchSoon();
      }
    } else if (m.t === "evict") {
      const old = S.map.get(m.id);
      if (old) { const n = (S.hostCount.get(old.host) || 1) - 1; n > 0 ? S.hostCount.set(old.host, n) : S.hostCount.delete(old.host); hostsChanged(); }
      S.map.delete(m.id);
      if (S.order[0] === m.id) S.order.shift(); else S.order = S.order.filter(x => x !== m.id);
    } else if (m.t === "rules") {
      loadRules();
    } else if (m.t === "clear") {
      S.map.clear(); S.order = []; S.sel = null; S.hostCount.clear(); hostsChanged(); showEmptyDetail();
    }
    renderSoon();
  };
}
function put(e, isNew) {
  if (isNew && !S.map.has(e.id)) S.order.push(e.id);
  S.map.set(e.id, e);
  if (isNew) { S.hostCount.set(e.host, (S.hostCount.get(e.host) || 0) + 1); hostsChanged(); }
  if (e.type && !S.types.has(e.type)) { S.types.add(e.type); addOpt("#type", e.type); }
}
function addOpt(sel, v) {
  const o = document.createElement("option"); o.value = v; o.textContent = v; $(sel).appendChild(o);
}

let searchTimer = null;
function searchSoon() { clearTimeout(searchTimer); searchTimer = setTimeout(runSearch, 220); }
async function runSearch() {
  S.q = $("#q").value.trim();
  if (!S.q) { S.match = null; renderSoon(); if (S.sel) loadDetail(S.sel, true); return; }
  const ids = await (await fetch("/api/search?q=" + encodeURIComponent(S.q))).json();
  S.match = new Set(ids);
  renderSoon();
  if (S.sel) loadDetail(S.sel, true);
}

function visible() {
  const hs = S.hostSel, st = $("#status").value, type = $("#type").value, gql = $("#gqlOnly").checked;
  const out = [];
  for (const id of S.order) {
    const e = S.map.get(id);
    if (!e) continue;
    if (hs.size && !hs.has(e.host)) continue;
    if (type && e.type !== type) continue;
    if (gql && !e.gql) continue;
    if (S.match && !S.match.has(id)) continue;
    if (st === "pending" && (e.done || e.tunnel)) continue;
    if (st === "2" && !(e.status >= 200 && e.status < 300)) continue;
    if (st === "3" && !(e.status >= 300 && e.status < 400)) continue;
    if (st === "bad" && !(e.error || e.status >= 400)) continue;
    if (st === "gqlerr" && !e.gqlErrors) continue;
    if (st === "ws" && e.type !== "websocket") continue;
    out.push(e);
  }
  return out;
}
function label(e) {
  if (e.tunnel) {
    const btn = intercepting(e.host) ? '<span class="badge map">ya se intercepta: recarga la pestaña</span>'
      : `<button class="inl primary" data-intercept="${esc(e.host)}">Interceptar</button>`;
    const why = R.exclude.some(f => hostIn(f, e.host)) ? "excluido" : "no interceptado";
    return `<span class="badge tun">🔒 cifrado</span> <span class="dim">${why}</span>${btn}`;
  }
  let mapped = e.mapped ? '<span class="badge map">mapeada</span>' : "";
  if (e.replayOf) mapped += e.replayOf > 0 ? `<span class="badge rep">reenviada de #${e.replayOf}</span>` : '<span class="badge rep">nueva</span>';
  if (e.gql) {
    const ops = e.gql.map(o => `<span class="op ${esc(o.type)}">${esc(o.type)}</span><span class="opname">${hl(o.name || "(anónima)")}</span>`).join(" ");
    const err = e.gqlErrors ? '<span class="badge err">errors</span>' : "";
    return `${ops}${err}${mapped} <span class="dim">${hl(e.path)}</span>`;
  }
  return hl(e.path) + mapped;
}
let rendering = false;
function renderSoon() { if (!rendering) { rendering = true; requestAnimationFrame(render); } }
function render() {
  rendering = false;
  const list = $("#list");
  const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
  const rows = visible();
  const now = Date.now();
  let t0 = Infinity, t1 = 0, pending = false;
  for (const e of rows) {
    if (e.tunnel) continue; // tunnels last minutes: they do not count toward the waterfall scale
    const end = e.done ? e.start + e.dur : now;
    if (!e.done) pending = true;
    if (e.start < t0) t0 = e.start;
    if (end > t1) t1 = end;
  }
  if (t0 === Infinity) { t0 = now; t1 = now + 1; }
  const span = Math.max(1, t1 - t0);
  const html = [];
  for (const e of rows) {
    const end = e.done ? e.start + e.dur : now;
    const left = ((e.start - t0) / span) * 100, width = Math.max(0.3, ((end - e.start) / span) * 100);
    const barCls = !e.done ? "pend" : (e.error || e.status >= 400 || e.gqlErrors) ? "bad" : e.gql ? "gql" : "";
    const size = e.tunnel ? (e.done ? `↑${fmtBytes(e.sent)} ↓${fmtBytes(e.size)}` : "…") : (e.done ? fmtBytes(e.size) : "…");
    const time = e.tunnel ? (e.done ? fmtMs(e.dur) : '<span class="dim">abierto</span>') : (e.done ? fmtMs(e.dur) : '<span class="dim">' + fmtMs(now - e.start) + "</span>");
    const bar = e.tunnel ? "" : `<div class="wf"><i class="${barCls}" style="left:${left.toFixed(2)}%;width:${width.toFixed(2)}%"></i></div>`;
    html.push(`<tr data-id="${e.id}" class="${e.id === S.sel ? "sel" : ""} ${e.tunnel ? "tun" : ""}">` +
      `<td class="dim">${e.id}</td>` +
      `<td class="m-${esc(e.method)}">${esc(e.method)}</td>` +
      `<td class="${statusCls(e)}" title="${esc(explainError(e.error))}">${statusTxt(e)}</td>` +
      `<td title="${esc(e.host)}">${hl(e.host)}</td>` +
      `<td title="${esc(e.path)}">${label(e)}</td>` +
      `<td class="dim">${esc(e.type || "")}</td>` +
      `<td class="num">${size}</td>` +
      `<td class="num">${time}</td>` +
      `<td>${bar}</td></tr>`);
  }
  $("#rows").innerHTML = html.join("");
  renderEmptyList(rows.length);
  const total = S.order.length;
  $("#count").textContent = rows.length === total ? `${total} peticiones` : `${rows.length} de ${total}`;
  if ($("#follow").checked && atBottom) list.scrollTop = list.scrollHeight;
  if (pending) setTimeout(renderSoon, 400);
}

let emptyKey = null;
function renderEmptyList(visibleCount) {
  const el = $("#emptyList");
  let key, html;
  if (!S.order.length) {
    const intercepting = R.all || R.filter.length > 0;
    key = "none|" + R.proxyAddr + "|" + intercepting;
    const where = R.proxyAddr ? `el proxy <code>${esc(R.proxyAddr)}</code>` : "el proxy";
    html = `<div class="steps"><h3>Esperando peticiones…</h3><ol>` +
      `<li>Navega en el Chrome aislado (se abre con <code>-chrome</code>) o configura tu navegador para usar ${where}.</li>` +
      `<li>Haz clic en una petición de la lista para ver su detalle.</li>` +
      `<li>Usa <b>Mapear…</b> en el detalle para mandar una ruta a tu localhost.</li></ol>` +
      (intercepting ? "" : `<div class="note2">Todavía no interceptas ningún sitio: lo que navegues aparece como 🔒 cifrado, con un botón para interceptarlo.<br><button class="primary" data-act="sites" style="margin-top:8px">Agregar un sitio</button></div>`) +
      `</div>`;
  } else if (!visibleCount) {
    key = "filtered";
    html = `<div class="steps"><h3>Ninguna petición coincide con los filtros</h3><div class="dim">Hay ${S.order.length} en memoria, pero la búsqueda o los filtros las ocultan.</div><button class="primary" data-act="clearFilters" style="margin-top:10px">Quitar filtros</button></div>`;
  } else { el.style.display = "none"; emptyKey = null; return; }
  el.style.display = "block";
  if (key !== emptyKey) { el.innerHTML = html; emptyKey = key; }
}
function clearFilters() {
  $("#q").value = ""; S.q = ""; S.match = null;
  $("#gqlOnly").checked = false; $("#status").value = ""; $("#type").value = "";
  setHosts([]);
  if (S.sel) loadDetail(S.sel, true);
}
$("#emptyList").addEventListener("click", ev => {
  const b = ev.target.closest("[data-act]"); if (!b) return;
  if (b.dataset.act === "sites") openRules(); else if (b.dataset.act === "clearFilters") clearFilters();
});
function showEmptyDetail() { const d = $("#detail"); d.className = "empty"; d.textContent = "Selecciona una petición de la lista para ver su request, response y headers."; S.detail = null; }
async function loadDetail(id, keepTab) {
  const r = await fetch("/api/entries/" + id);
  if (!r.ok) return;
  const e = await r.json();
  if (S.sel !== id) return;
  const fresh = !S.detail || S.detail.id !== e.id; // a different request than the one on screen
  S.detail = e;
  if (!keepTab || !S.tab || (S.tab === "gql" && !e.gql) || (fresh && !S.tabPinned)) S.tab = defaultTab(e);
  renderDetail();
}
function kv(obj) {
  const keys = Object.keys(obj || {}).sort();
  if (!keys.length) return '<div class="dim">—</div>';
  return '<table class="kv">' + keys.map(k => (obj[k] || []).map(v => `<tr><td>${hl(k)}</td><td>${hl(v)}</td></tr>`).join("")).join("") + "</table>";
}
function qsTable(u) {
  try {
    const p = new URL(u).searchParams; const rows = [];
    for (const [k, v] of p) rows.push(`<tr><td>${hl(k)}</td><td>${hl(v)}</td></tr>`);
    return rows.length ? '<table class="kv">' + rows.join("") + "</table>" : "";
  } catch { return ""; }
}
function bodyBlock(text, binary, truncated, size) {
  if (binary) return `<div class="dim">Contenido binario (${fmtBytes(size)}), no se muestra.</div>`;
  if (!text) return '<div class="dim">Sin body</div>';
  const note = truncated ? `<div class="note">Body recortado: se guardaron los primeros MB de ${fmtBytes(size)} (ajusta con -body-mb).</div>` : "";
  return note + `<pre>${hl(pretty(text))}</pre>`;
}
function gqlPane(e) {
  let resp = null;
  try { resp = JSON.parse(e.respBody); } catch {}
  return e.gql.map((op, i) => {
    const r = Array.isArray(resp) ? resp[i] : resp;
    const errs = r && r.errors && r.errors.length ? `<h4>Errors</h4><pre class="errbox">${hl(pretty(r.errors))}</pre>` : "";
    const data = r && "data" in r ? `<h4>Data</h4><pre>${hl(pretty(r.data))}</pre>` : (!e.done ? '<h4>Respuesta</h4><div class="dim">Pendiente…</div>' : "");
    const query = op.query ? `<h4>Query</h4><pre>${hl(op.query)}</pre>` :
      (op.persisted ? '<h4>Query</h4><div class="dim">Persisted query: solo se envió el hash (ver extensions en la pestaña Request).</div>' : "");
    const vars = op.variables ? `<h4>Variables</h4><pre>${hl(pretty(op.variables))}</pre>` : "";
    return `<div class="opcard"><span class="op ${esc(op.type)}">${esc(op.type)}</span><span class="opname">${hl(op.name || "(anónima)")}</span>` +
      (op.persisted ? '<span class="badge pq">persisted</span>' : "") +
      (e.gql.length > 1 ? ` <span class="dim">· operación ${i + 1} de ${e.gql.length} del lote</span>` : "") +
      query + vars + errs + data + "</div>";
  }).join("");
}
function renderDetail() {
  const e = S.detail, d = $("#detail");
  if (!e) return showEmptyDetail();
  d.className = "";
  if (e.tunnel) {
    const inSites = intercepting(e.host);
    d.innerHTML = `<div class="pane tunbox"><div class="big">🔒 <b>${esc(e.host)}</b>: conexión HTTPS cifrada, no interceptada</div>` +
      `<div class="dim">${e.error ? `<span class="sE">${esc(explainError(e.error))} ${esc(e.error)}</span>` : e.done ? `Duró ${fmtMs(e.durationMs)} · enviados ${fmtBytes(e.reqSize)} · recibidos ${fmtBytes(e.respSize)}` : "Conexión abierta"} · ${new Date(e.start).toLocaleTimeString()}</div>` +
      `<p>${R.exclude.some(f => hostIn(f, e.host)) ? "Este sitio está en <b>Excluidos</b>" : "Este sitio no está en <b>Sitios</b>"}, así que el proxy solo lo deja pasar: no puede ver las URLs, los headers ni los bodies de lo que viaja por aquí. ` +
      `Una conexión de estas lleva muchas peticiones (keep-alive), por eso los bytes son del total.</p>` +
      (inSites ? `<p style="color:var(--ok)">Ya se intercepta. Recarga la pestaña de ese sitio para que las conexiones nuevas se descifren.</p>`
               : `<button class="primary" id="tunIntercept">Interceptar ${esc(e.host)}</button>` +
                 (R.all ? "" : ` <span class="dim" style="margin-left:8px">o todo el dominio:</span> <button id="tunInterceptAll">*.${esc(baseDomain(e.host))}</button>`)) +
      `</div>`;
    $("#tunIntercept")?.addEventListener("click", () => interceptHost(e.host));
    $("#tunInterceptAll")?.addEventListener("click", () => interceptHost("*." + baseDomain(e.host)));
    return;
  }
  const st = e.error ? '<span class="sE">ERR</span>' : e.status ? `<span class="${statusCls(e)}">${e.status} ${esc(e.statusText || "")}</span>` : '<span class="sP">pendiente…</span>';
  const urlBlock = e.mappedUrl
    ? `<div class="maplines"><span class="lbl">Original</span><span>${hl(e.url)}</span><span class="lbl">Destino</span><span class="to">${esc(e.mappedUrl)}</span></div>`
    : hl(e.url);
  let extra = "";
  if (e.error) { const hint = explainError(e.error); extra += `<div class="errmsg">${hint ? `<b>${esc(hint)}</b>` : ""}<code>${esc(e.error)}</code></div>`; }
  if (e.replayOf > 0) extra += `<div class="meta">↻ reenviada desde <a href="#" data-goto="${e.replayOf}" style="color:var(--sub)">#${e.replayOf}</a></div>`;
  const tabs = [];
  if (e.gql) tabs.push(["gql", "GraphQL"]);
  tabs.push(["req", "Request"], ["resp", "Response"], ["hdr", "Headers"]);
  let pane = "";
  if (S.tab === "gql") pane = gqlPane(e);
  else if (S.tab === "req") {
    const qs = qsTable(e.url);
    pane = (qs ? "<h4>Query string</h4>" + qs : "") + "<h4>Body</h4>" + bodyBlock(e.reqBody, e.reqBinary, e.reqTruncated, e.reqSize);
  } else if (S.tab === "resp") {
    pane = `<h4>Body · ${esc(e.contentType || "sin content-type")} · ${fmtBytes(e.respSize)}</h4>` +
      (e.done ? bodyBlock(e.respBody, e.respBinary, e.respTruncated, e.respSize) : '<div class="dim">Pendiente…</div>');
  } else {
    pane = "<h4>Request headers</h4>" + kv(e.reqHeaders) + "<h4>Response headers</h4>" + kv(e.respHeaders);
  }
  d.innerHTML =
    `<div class="dhead"><span class="m-${esc(e.method)}" style="font-weight:700">${esc(e.method)}</span>` +
    `<div class="url">${urlBlock}${extra}</div>` +
    `<span class="meta">${st} · ${e.done ? fmtMs(e.durationMs) : "…"} · ${new Date(e.start).toLocaleTimeString()}</span>` +
    `<div class="btns"><span class="grp"><button class="small primary" id="replayIt" title="Edita método, URL, headers y body, y vuelve a enviar la petición">Editar y reenviar</button><button class="small primary" id="mapIt" title="Manda esta ruta a otra URL, por ejemplo tu localhost">Mapear…</button></span>` +
    `<span class="grp"><button class="small" id="cpCurl" title="Copia la petición como comando cURL">Copiar cURL</button><button class="small" id="cpUrl" title="Copia la URL original">Copiar URL</button></span>` +
    `<span class="grp sepl"><button class="small" id="onlyHost" title="Muestra en la lista solo las peticiones de ${esc(e.host)}">Filtrar por este host</button><button class="small" id="exclIt" title="Deja de descifrar ${esc(e.host)}: sus conexiones pasan cifradas, sin verse aquí. Se puede deshacer.">Dejar de interceptar este host</button></span></div></div>` +
    `<div class="tabs">${tabs.map(([k, n]) => `<button data-tab="${k}" class="${S.tab === k ? "on" : ""}">${n}</button>`).join("")}</div>` +
    `<div class="pane">${pane}</div>`;
  d.style.setProperty("--dh", d.querySelector(".dhead").offsetHeight + "px");
  $("#cpCurl").onclick = ev => copy(curlOf(e), ev.target);
  $("#mapIt").onclick = () => mapThis(e);
  $("#replayIt").onclick = () => openComposer(e);
  $("#exclIt").onclick = () => excludeHost(e.host);
  $("#onlyHost").onclick = () => setHosts([e.host]);
  $("#cpUrl").onclick = ev => copy(e.url, ev.target);
  d.querySelectorAll("[data-goto]").forEach(a => a.onclick = ev => { ev.preventDefault(); select(+a.dataset.goto); });
  d.querySelectorAll(".tabs button").forEach(b => b.onclick = () => { S.tab = b.dataset.tab; S.tabPinned = true; renderDetail(); });
}
function curlOf(e) {
  const q = s => "'" + String(s).replace(/'/g, "'\\''") + "'";
  const parts = ["curl " + q(e.url)];
  if (e.method !== "GET") parts.push("-X " + q(e.method));
  for (const [k, vs] of Object.entries(e.reqHeaders || {})) {
    if (/^(content-length|accept-encoding|host|connection)$/i.test(k)) continue;
    for (const v of vs) parts.push("-H " + q(k + ": " + v));
  }
  if (e.reqBody) parts.push("--data-raw " + q(e.reqBody));
  parts.push("--compressed");
  return parts.join(" \\\n  ");
}
async function copy(text, btn) {
  try { await navigator.clipboard.writeText(text); } catch {
    const t = document.createElement("textarea"); t.value = text; document.body.appendChild(t); t.select(); document.execCommand("copy"); t.remove();
  }
  const old = btn.textContent; btn.textContent = "¡Copiado!"; setTimeout(() => btn.textContent = old, 1000);
}

$("#rows").addEventListener("click", ev => {
  const ib = ev.target.closest("[data-intercept]");
  if (ib) { ev.stopPropagation(); interceptHost(ib.dataset.intercept); return; }
  const tr = ev.target.closest("tr"); if (!tr) return;
  select(+tr.dataset.id);
});
function select(id) {
  S.sel = id; renderSoon(); loadDetail(id, true);
}
document.addEventListener("keydown", ev => {
  if ($("#cmodal").classList.contains("on")) {
    if (ev.key === "Escape") closeComposer();
    if (ev.key === "Enter" && (ev.metaKey || ev.ctrlKey)) { ev.preventDefault(); sendComposer(); }
    return;
  }
  if ($("#modal").classList.contains("on")) {
    if (ev.key === "Escape") { if ($("#unsavedBar").classList.contains("on")) $("#unsavedBar").classList.remove("on"); else closeRules(); }
    return;
  }
  if (ev.key === "/" && !/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName)) { ev.preventDefault(); $("#q").focus(); return; }
  if (ev.key === "Escape" && document.activeElement === $("#q")) { $("#q").value = ""; runSearch(); $("#q").blur(); return; }
  if ((ev.key === "ArrowDown" || ev.key === "ArrowUp") && document.activeElement.tagName !== "INPUT" && document.activeElement.tagName !== "SELECT") {
    const rows = visible(); if (!rows.length) return;
    let i = rows.findIndex(e => e.id === S.sel);
    i = ev.key === "ArrowDown" ? Math.min(rows.length - 1, i + 1) : Math.max(0, i - 1);
    ev.preventDefault(); select(rows[i].id);
    const tr = document.querySelector(`tr[data-id="${rows[i].id}"]`); if (tr) tr.scrollIntoView({ block: "nearest" });
  }
});
$("#q").addEventListener("input", searchSoon);
for (const id of ["#gqlOnly", "#status", "#type"]) $(id).addEventListener("change", renderSoon);
let clearTimer = null;
$("#clear").onclick = () => {
  const b = $("#clear");
  if (!clearTimer) {
    b.textContent = "¿Borrar todo?";
    clearTimer = setTimeout(() => { clearTimer = null; b.textContent = "Limpiar"; }, 3000);
    return;
  }
  clearTimeout(clearTimer); clearTimer = null; b.textContent = "Limpiar";
  fetch("/api/clear", { method: "POST" });
};
$("#har").onclick = () => { location.href = "/api/har?ids=" + visible().map(e => e.id).join(","); };
$("#split").addEventListener("mousedown", ev => {
  ev.preventDefault();
  const main = document.querySelector("main"), top = main.getBoundingClientRect().top, h = main.clientHeight;
  const move = e => { const y = Math.min(Math.max(e.clientY - top, 80), h - 80); $("#list").style.flex = `0 0 ${y}px`; $("#detail").style.flex = "1 1 auto"; };
  const up = () => { removeEventListener("mousemove", move); removeEventListener("mouseup", up); };
  addEventListener("mousemove", move); addEventListener("mouseup", up);
});
const R = { saved: [], edit: [], filter: [], exclude: [], all: true, path: "", proxyAddr: "", errors: [], hit: -1 };
// Header badge (active mapping rules) and interception-mode chip: one place that keeps them in sync.
function updateBadges() {
  const n = R.saved.filter(r => !r.disabled).length, b = $("#rulesN");
  b.textContent = n; b.style.display = n ? "inline-block" : "none";
  b.title = `${n} ${n === 1 ? "regla de mapeo activa" : "reglas de mapeo activas"}`;
  const m = modeLabel(R.all, R.filter.length, R.exclude.length), c = $("#modeChip");
  c.textContent = m.text; c.classList.toggle("warn", m.warn);
}
$("#modeChip").onclick = () => openRules();
async function loadRules() {
  const d = await (await fetch("/api/rules")).json();
  R.saved = d.rules || []; R.filter = d.filter || []; R.exclude = d.exclude || []; R.all = !!d.all; R.path = d.configPath || ""; R.proxyAddr = d.proxyAddr || "";
  updateBadges(); renderSoon();
  return d;
}
const clone = x => JSON.parse(JSON.stringify(x));
// Fixed key order: clearing and retyping a field must not look like a change.
const ruleKeys = x => JSON.stringify(x, ["from", "to", "operation", "disabled"]);
const isDirty = () => ruleKeys(R.edit) !== ruleKeys(R.saved);
async function openRules(prefill) {
  await loadRules();
  R.edit = clone(R.saved); R.errors = []; R.hit = -1;
  $("#unsavedBar").classList.remove("on");
  $("#rulesHint").innerHTML =
    `Gana la primera regla activa que coincida, así que pon las más específicas arriba.<br>` +
    `Con <code>*</code> al final se conserva el resto del path y del query: <code>https://sitio.com/api/*</code> → <code>http://localhost:8080/api/*</code>. Sin <code>*</code> la coincidencia es exacta (el query se agrega solo).<br>` +
    `Para responder con un archivo local usa <code>file:///ruta/mock.json</code>, o <code>file:///ruta/mocks/*</code> para una carpeta.<br>` +
    `Con <b>Operación GraphQL</b> (nombre exacto) la regla solo aplica a esa operación; vacía aplica a cualquiera.<br>` +
    `Al guardar con <b>Guardar y aplicar</b> entran en efecto al instante y se escriben en <code>${esc(R.path)}</code>.`;
  renderSites();
  $("#saveMsg").textContent = ""; $("#saveMsg").className = "msg";
  $("#mapScope").style.display = prefill ? "flex" : "none";
  if (prefill) {
    R.edit.unshift(prefill.rule);
    $("#testUrl").value = prefill.url;
    $("#testOp").value = prefill.rule.operation || "";
    R.scopeUrl = new URL(prefill.url);
    applyScope(prefill.rule.operation ? "path" : "site");
  } else retest();
  renderRules();
  $("#modal").classList.add("on");
  if (!prefill && !R.filter.length) $("#siteIn").focus();
}
function renderSites() {
  $("#allSites").checked = R.all;
  $("#listPart").style.display = R.all ? "none" : "block";
  $("#siteChips").innerHTML = R.filter.length
    ? R.filter.map((f, i) => `<span class="chip">${esc(f)}<button data-rm="${i}" title="Quitar" aria-label="Quitar ${esc(f)}">✕</button></span>`).join("")
    : '<span class="dim" style="font-size:12px">Ninguno: no se intercepta nada.</span>';
  $("#exclChips").innerHTML = R.exclude.length
    ? R.exclude.map((f, i) => `<span class="chip ex">${esc(f)}<button data-rmx="${i}" title="Quitar exclusión" aria-label="Quitar exclusión ${esc(f)}">✕</button></span>`).join("")
    : '<span class="dim" style="font-size:12px">Ninguno.</span>';
}
// intercepting(host): same logic as the proxy (exclusions win; then all or the list).
function intercepting(host) {
  if (R.exclude.some(f => hostIn(f, host))) return false;
  return R.all || R.filter.some(f => hostIn(f, host));
}
async function saveSites(next, okText) {
  const m = $("#siteMsg");
  const body = { all: R.all, filter: R.filter, exclude: R.exclude, ...next };
  const res = await fetch("/api/filter", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const d = await res.json();
  if (!res.ok) { m.className = "err"; m.textContent = d.error || "No se pudo guardar."; toast(d.error || "No se pudo guardar", true); return false; }
  R.all = !!d.all; R.filter = d.filter || []; R.exclude = d.exclude || [];
  renderSites(); updateBadges(); renderSoon(); if (S.detail) renderDetail();
  m.className = d.saveError ? "err" : "ok";
  m.textContent = d.saveError ? "Aplicado, pero no se pudo guardar en el archivo: " + d.saveError : okText;
  return true;
}
async function addSite() {
  const v = $("#siteIn").value.trim(); if (!v) return;
  if (await saveSites({ filter: [...R.filter, v] }, `✓ Interceptando también ${v}. Recarga la pestaña.`)) $("#siteIn").value = "";
}
async function addExcl() {
  const v = $("#exclIn").value.trim(); if (!v) return;
  if (await saveSites({ exclude: [...R.exclude, v] }, `✓ ${v} excluido: ya no se descifra. Recarga la pestaña.`)) $("#exclIn").value = "";
}
$("#allSites").addEventListener("change", () => saveSites({ all: $("#allSites").checked },
  $("#allSites").checked ? "✓ Interceptando todos los sitios. Recarga las pestañas abiertas." : "✓ Solo se interceptan los sitios de la lista."));
$("#siteAdd").onclick = addSite;
$("#siteIn").addEventListener("keydown", ev => { if (ev.key === "Enter") addSite(); });
$("#exclAdd").onclick = addExcl;
$("#exclIn").addEventListener("keydown", ev => { if (ev.key === "Enter") addExcl(); });
$("#siteChips").addEventListener("click", async ev => {
  const b = ev.target.closest("[data-rm]"); if (!b) return;
  const gone = R.filter[+b.dataset.rm], prev = snapshotSites();
  if (await saveSites({ filter: R.filter.filter((_, i) => i !== +b.dataset.rm) }, `✓ ${gone} ya no se intercepta.`))
    toast(`✓ ${gone} ya no se intercepta.`, false, undoAction(prev));
});
$("#exclChips").addEventListener("click", ev => {
  const b = ev.target.closest("[data-rmx]"); if (!b) return;
  const gone = R.exclude[+b.dataset.rmx];
  saveSites({ exclude: R.exclude.filter((_, i) => i !== +b.dataset.rmx) }, `✓ ${gone} se vuelve a interceptar. Recarga la pestaña.`);
});
function closeModal() { $("#modal").classList.remove("on"); }
// Closing with unsaved rules asks inline (never a native dialog).
function closeRules() {
  if (isDirty()) { $("#unsavedBar").classList.add("on"); $("#ubKeep").focus(); return; }
  closeModal();
}
$("#ubKeep").onclick = () => $("#unsavedBar").classList.remove("on");
$("#ubDiscard").onclick = () => { R.edit = clone(R.saved); R.errors = []; retest(); $("#unsavedBar").classList.remove("on"); closeModal(); };
$("#ubSave").onclick = async () => { if (await saveRules()) { $("#unsavedBar").classList.remove("on"); closeModal(); } else $("#unsavedBar").classList.remove("on"); };
function renderRules() {
  const list = $("#ruleList");
  if (!R.edit.length) list.innerHTML = '<div class="dim" style="padding:10px 0">Sin reglas. Agrega una, o usa el botón "Mapear…" en el detalle de una petición.</div>';
  else list.innerHTML = R.edit.map((r, i) =>
    `<div class="rule ${r.disabled ? "off" : ""} ${i === R.hit ? "hit" : ""}" data-i="${i}">` +
    `<span class="idx">${i + 1}</span>` +
    `<input type="checkbox" data-k="on" ${r.disabled ? "" : "checked"} title="Activa">` +
    `<input type="text" data-k="from" value="${esc(r.from)}" placeholder="https://www.sitio.com/api/*" spellcheck="false">` +
    `<span class="arrow">→</span>` +
    `<input type="text" data-k="to" value="${esc(r.to)}" placeholder="http://localhost:8080/api/* o file:///ruta/mock.json" spellcheck="false">` +
    `<input type="text" data-k="operation" value="${esc(r.operation)}" placeholder="Operación (opcional)" aria-label="Operación GraphQL de la regla ${i + 1}" spellcheck="false">` +
    `<span class="act"><button data-a="up" title="Subir" aria-label="Subir regla ${i + 1}">↑</button> <button data-a="down" title="Bajar" aria-label="Bajar regla ${i + 1}">↓</button> <button data-a="del" title="Borrar" aria-label="Borrar regla ${i + 1}">✕</button></span>` +
    (R.errors[i] ? `<div class="err">${esc(R.errors[i])}</div>` : "") + `</div>`).join("");
  $("#ruleCols").style.display = R.edit.length ? "grid" : "none";
  syncDirty();
}
function syncDirty() {
  const d = isDirty();
  $("#dirty").textContent = d ? "● cambios sin guardar" : "";
  $("#saveRules").disabled = !d; $("#mCancel").disabled = !d;
}
$("#ruleList").addEventListener("input", ev => {
  const row = ev.target.closest(".rule"); if (!row) return;
  const r = R.edit[+row.dataset.i], k = ev.target.dataset.k;
  if (k === "on") { r.disabled = !ev.target.checked; if (!r.disabled) delete r.disabled; row.classList.toggle("off", !!r.disabled); }
  else if (k === "operation" && !ev.target.value) delete r.operation;
  else r[k] = ev.target.value;
  syncDirty();
  retest(k === "on" ? 0 : 300); // text input: no re-render (keeps focus and caret) and debounced
});
$("#ruleList").addEventListener("click", ev => {
  const b = ev.target.closest("button"); if (!b) return;
  const i = +b.closest(".rule").dataset.i, a = b.dataset.a;
  if (a === "del") R.edit.splice(i, 1);
  if (a === "up" && i > 0) [R.edit[i - 1], R.edit[i]] = [R.edit[i], R.edit[i - 1]];
  if (a === "down" && i < R.edit.length - 1) [R.edit[i + 1], R.edit[i]] = [R.edit[i], R.edit[i + 1]];
  R.errors = []; retest(); renderRules();
});
$("#addRule").onclick = () => {
  const host = R.filter.find(f => !f.startsWith("*.")) || (R.filter[0] || "").replace(/^\*\./, "");
  R.edit.push({ from: host ? `https://${host}/` : "", to: "http://localhost:3000/" });
  retest(); renderRules();
  const inputs = document.querySelectorAll('.rule input[data-k="from"]'); inputs[inputs.length - 1]?.focus();
};
// The one place that decides what the test result shows: call after any change to R.edit or #testUrl.
// Empty URL clears the result; otherwise it re-tests the current R.edit (debounced when delay > 0).
function markHit() { document.querySelectorAll("#ruleList .rule").forEach((row, i) => row.classList.toggle("hit", i === R.hit)); }
async function runTest(url, seq) {
  const d = await (await fetch("/api/rules/test", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ url, operation: $("#testOp").value.trim(), rules: R.edit }) })).json();
  if (seq !== R.testSeq) return; // a newer edit superseded this response
  R.hit = d.rule ?? -1; markHit();
  $("#testOut").innerHTML = d.error ? `<span class="sE">${esc(d.error)}</span>` :
    d.rule >= 0 ? `<span style="color:var(--ok)">Regla ${d.rule + 1}</span> ⇒ ${esc(d.target)}` : `<span class="dim">${esc(d.note)}</span>`;
}
function retest(delay = 0) {
  clearTimeout(R.testTimer);
  const seq = R.testSeq = (R.testSeq || 0) + 1, url = $("#testUrl").value.trim();
  R.hit = -1; markHit(); // never keep a highlight that belongs to the previous rules
  if (!url) { $("#testOut").innerHTML = ""; return; }
  if (!delay) return runTest(url, seq);
  R.testTimer = setTimeout(() => runTest(url, seq), delay);
}
$("#testBtn").onclick = () => retest();
for (const id of ["#testUrl", "#testOp"]) $(id).addEventListener("keydown", ev => { if (ev.key === "Enter") retest(); });
// Saves the edited rules; true when applied. On validation errors it shows them and focuses the first invalid field.
async function saveRules() {
  const res = await fetch("/api/rules", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ rules: R.edit }) });
  const d = await res.json();
  const msg = $("#saveMsg");
  if (res.status === 422) {
    R.errors = d.errors || []; renderRules();
    msg.className = "msg err"; msg.textContent = "Hay reglas con errores; no se aplicó nada.";
    const i = R.errors.findIndex(Boolean);
    if (i >= 0) {
      const field = /destino/i.test(R.errors[i]) && !/origen/i.test(R.errors[i]) ? "to" : "from";
      document.querySelector(`.rule[data-i="${i}"] input[data-k="${field}"]`)?.focus();
    }
    return false;
  }
  R.saved = d.rules || []; R.edit = clone(R.saved); R.errors = [];
  updateBadges();
  retest(); renderRules();
  if (d.saveError) { msg.className = "msg err"; msg.textContent = "Aplicadas, pero no se pudieron guardar en el archivo: " + d.saveError; }
  else { msg.className = "msg ok"; msg.textContent = `✓ Aplicadas y guardadas (${new Date().toLocaleTimeString()}). Recarga el sitio para verlas en acción.`; }
  return true;
}
$("#saveRules").onclick = saveRules;
$("#mClose").onclick = closeRules;
$("#mCancel").onclick = () => { R.edit = clone(R.saved); R.errors = []; retest(); renderRules(); $("#saveMsg").textContent = ""; };
$("#modal").addEventListener("mousedown", ev => { if (ev.target.id === "modal") closeRules(); });
$("#rulesBtn").onclick = () => openRules();
function mapThis(e) {
  const rule = { from: "", to: "http://localhost:3000/*" };
  if (e.gql?.length === 1 && e.gql[0].name) rule.operation = e.gql[0].name;
  openRules({ url: e.url, rule });
}
// applyScope rewrites the new rule (the first one) according to the scope, keeping the target host you already typed.
function applyScope(scope) {
  const u = R.scopeUrl; if (!u || !R.edit.length) return;
  const r = R.edit[0];
  const local = r.to.startsWith("file:") ? r.to : ""; // a file target is kept as typed
  let toOrigin = "http://localhost:3000";
  try { const t = new URL(r.to.replace(/\*$/, "")); toOrigin = t.origin; } catch {}
  const dir = u.pathname.replace(/[^/]*$/, "");
  if (scope === "site") { r.from = u.origin + "/*"; r.to = toOrigin + "/*"; }
  if (scope === "dir") { r.from = u.origin + dir + "*"; r.to = toOrigin + dir + "*"; }
  if (scope === "path") { r.from = u.origin + u.pathname; r.to = toOrigin + u.pathname; }
  if (local) r.to = local;
  $("#scopeDesc").textContent = scope === "site" ? `todo ${u.host}, cualquier ruta` : scope === "dir" ? `todo lo que empiece con ${dir}` : `solo ${u.pathname} (cualquier query)`;
  document.querySelectorAll("#mapScope [data-scope]").forEach(b => b.classList.toggle("on", b.dataset.scope === scope));
  R.errors = []; retest(); renderRules();
  const t = document.querySelector('.rule input[data-k="to"]'); if (t) { t.focus(); if (!local) t.setSelectionRange(0, toOrigin.length); }
}
document.querySelectorAll("#mapScope [data-scope]").forEach(b => b.onclick = () => applyScope(b.dataset.scope));
const C = { src: null, gqlObj: null };
function headersToText(h) {
  const skip = /^(content-length|host|connection|proxy-connection|keep-alive|transfer-encoding|accept-encoding)$/i;
  return Object.keys(h || {}).sort().flatMap(k => skip.test(k) ? [] : h[k].map(v => `${k}: ${v}`)).join("\n");
}
function textToHeaders(t) {
  const h = {};
  for (const line of t.split("\n")) {
    const i = line.indexOf(":");
    if (i <= 0) continue;
    const k = line.slice(0, i).trim(), v = line.slice(i + 1).trim();
    if (!k) continue;
    (h[k] = h[k] || []).push(v);
  }
  return h;
}
// GET/HEAD rarely carry a body: keep the field behind "Agregar body" unless it already has content.
function setGqlMode(on) {
  $("#cGqlFields").style.display = on ? "grid" : "none";
  const noBody = /^(GET|HEAD)$/.test($("#cMethod").value);
  const showBody = !on && (!noBody || C.bodyOpen || $("#cBody").value.trim() !== "");
  $("#cRawField").style.display = showBody ? "block" : "none";
  $("#cAddBody").style.display = !on && !showBody ? "block" : "none";
}
$("#cMethod").addEventListener("change", () => setGqlMode($("#cGql").checked && $("#cGqlWrap").style.display !== "none"));
$("#cAddBody").onclick = () => { C.bodyOpen = true; setGqlMode(false); $("#cBody").focus(); };
function openComposer(e) {
  C.src = e || null; C.gqlObj = null; C.bodyOpen = false;
  let obj = null;
  if (e && e.reqBody) { try { obj = JSON.parse(e.reqBody); } catch {} }
  const gqlable = !!(obj && !Array.isArray(obj) && typeof obj === "object" && ("query" in obj || "operationName" in obj || "extensions" in obj));
  if (e) {
    $("#cTitle").textContent = `Editar y reenviar #${e.id}`;
    $("#cMethod").value = e.method; $("#cUrl").value = e.url;
    $("#cHeaders").value = headersToText(e.reqHeaders);
    $("#cBody").value = obj ? JSON.stringify(obj, null, 2) : (e.reqBody || "");
  } else {
    const host = (R.filter.find(f => !f.startsWith("*.")) || (R.filter[0] || "").replace(/^\*\./, ""));
    $("#cTitle").textContent = "Nueva petición";
    $("#cMethod").value = "POST"; $("#cUrl").value = host ? `https://${host}/graphql` : "";
    $("#cHeaders").value = "Content-Type: application/json"; $("#cBody").value = "";
  }
  $("#cGqlWrap").style.display = gqlable || !e ? "flex" : "none";
  $("#cGql").checked = gqlable;
  if (gqlable) {
    C.gqlObj = obj;
    $("#cOp").value = obj.operationName || "";
    $("#cQuery").value = obj.query || "";
    $("#cVars").value = obj.variables == null ? "" : JSON.stringify(obj.variables, null, 2);
  } else { $("#cOp").value = ""; $("#cQuery").value = ""; $("#cVars").value = ""; }
  $("#cVarsErr").textContent = "";
  $("#cMsg").className = "msg"; $("#cMsg").textContent = "Se envía con tus cookies y tokens: actúa como tú.";
  setGqlMode($("#cGql").checked);
  $("#cmodal").classList.add("on");
  ($("#cGql").checked ? $("#cVars") : $("#cUrl")).focus();
}
function closeComposer() { $("#cmodal").classList.remove("on"); }
$("#cGql").addEventListener("change", () => {
  const on = $("#cGql").checked;
  if (on) {
    let obj = {}; try { obj = JSON.parse($("#cBody").value || "{}"); } catch {}
    if (Array.isArray(obj)) { $("#cGql").checked = false; $("#cMsg").className = "msg err"; $("#cMsg").textContent = "Es un lote de operaciones: edítalo como body."; return; }
    C.gqlObj = obj; $("#cOp").value = obj.operationName || ""; $("#cQuery").value = obj.query || "";
    $("#cVars").value = obj.variables == null ? "" : JSON.stringify(obj.variables, null, 2);
  } else {
    const b = buildGqlBody(); if (b != null) $("#cBody").value = JSON.stringify(JSON.parse(b), null, 2);
  }
  setGqlMode($("#cGql").checked);
});
function buildGqlBody() {
  const obj = Object.assign({}, C.gqlObj || {});
  const op = $("#cOp").value.trim(), q = $("#cQuery").value, v = $("#cVars").value.trim();
  if (op) obj.operationName = op; else delete obj.operationName;
  if (q.trim()) obj.query = q; else delete obj.query;
  if (v) {
    try { obj.variables = JSON.parse(v); $("#cVarsErr").textContent = ""; }
    catch (err) { $("#cVarsErr").textContent = "JSON inválido: " + err.message; return null; }
  } else delete obj.variables;
  return JSON.stringify(obj);
}
let sending = false;
async function sendComposer() {
  if (sending) return;
  const gql = $("#cGql").checked && $("#cGqlWrap").style.display !== "none";
  const body = gql ? buildGqlBody() : $("#cBody").value;
  if (body == null) return;
  const headers = textToHeaders($("#cHeaders").value);
  if (body && !Object.keys(headers).some(k => k.toLowerCase() === "content-type") && gql) headers["Content-Type"] = ["application/json"];
  const msg = $("#cMsg");
  sending = true; $("#cSend").disabled = true; msg.className = "msg"; msg.textContent = "Enviando…";
  try {
    const res = await fetch("/api/replay", { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ method: $("#cMethod").value, url: $("#cUrl").value, headers, body,
        replayOf: C.src ? C.src.id : -1, applyRules: $("#cRules").checked }) });
    const d = await res.json();
    if (!res.ok) { msg.className = "msg err"; msg.textContent = d.error || "No se pudo enviar."; return; }
    closeComposer();
    if (d.id) { S.tab = null; select(d.id); setTimeout(() => document.querySelector(`tr[data-id="${d.id}"]`)?.scrollIntoView({ block: "nearest" }), 150); }
  } catch (err) { msg.className = "msg err"; msg.textContent = "Error: " + err.message; }
  finally { sending = false; $("#cSend").disabled = false; }
}
$("#cSend").onclick = sendComposer;
$("#cCancel").onclick = closeComposer;
$("#cClose").onclick = closeComposer;
$("#cmodal").addEventListener("mousedown", ev => { if (ev.target.id === "cmodal") closeComposer(); });
$("#newReq").onclick = () => openComposer(null);

function baseDomain(h) {
  const p = h.replace(/:\d+$/, "").split(".");
  const two = ["com.mx", "org.mx", "gob.mx", "edu.mx", "net.mx", "co.uk", "com.br", "com.ar", "com.co"];
  const last2 = p.slice(-2).join(".");
  return (two.includes(last2) ? p.slice(-3) : p.slice(-2)).join(".");
}
let toastTimer;
// Toast; with an action it stays longer and shows a button (e.g. "Deshacer").
function toast(msg, isErr, action) {
  const t = $("#toast"); t.className = isErr ? "err" : "";
  const span = document.createElement("span"); span.textContent = msg;
  t.replaceChildren(span);
  if (action) {
    const b = document.createElement("button"); b.className = "small"; b.textContent = action.label;
    b.onclick = () => { t.style.display = "none"; clearTimeout(toastTimer); action.fn(); };
    t.append(b);
  }
  t.style.display = "flex";
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.style.display = "none", action ? 8000 : 4500);
}
const snapshotSites = () => ({ all: R.all, filter: [...R.filter], exclude: [...R.exclude] });
const undoAction = prev => ({ label: "Deshacer", fn: async () => { if (await saveSites(prev, "")) toast("↩ Cambio deshecho."); } });
async function interceptHost(host) {
  const h = host.replace(/:\d+$/, ""), prev = snapshotSites();
  const excl = R.exclude.filter(f => !hostIn(f, h));
  const next = excl.length !== R.exclude.length ? { exclude: excl } : (R.all ? {} : { filter: [...R.filter, h] });
  if (await saveSites(next, "")) toast(`✓ Interceptando ${h}. Recarga la pestaña de ese sitio para ver sus peticiones.`, false, undoAction(prev));
}
async function excludeHost(host) {
  const h = host.replace(/:\d+$/, ""), prev = snapshotSites();
  if (await saveSites({ exclude: [...R.exclude, h] }, "")) toast(`✓ ${h} ya no se intercepta: sus conexiones pasan cifradas. Recarga la pestaña.`, false, undoAction(prev));
}

try { for (const h of JSON.parse(localStorage.getItem("mapproxy.hosts") || "[]")) S.hostSel.add(h); } catch {}
function saveHostSel() { try { localStorage.setItem("mapproxy.hosts", JSON.stringify([...S.hostSel])); } catch {} }
function setHosts(list) { S.hostSel = new Set(list); saveHostSel(); hostBtnLabel(); renderHostList(); renderSoon(); }
function hostBtnLabel() {
  const b = $("#hostBtn"), n = S.hostSel.size;
  b.textContent = n === 0 ? "Todos los hosts ▾" : n === 1 ? [...S.hostSel][0] + " ▾" : `${n} hosts ▾`;
  b.classList.toggle("on", n > 0);
  b.title = n ? [...S.hostSel].join("\n") : "Filtrar por host";
}
function matchedHosts() {
  const q = $("#hostQ").value.trim().toLowerCase();
  const all = [...S.hostCount.entries()];
  all.sort((a, b) => (S.hostSel.has(b[0]) - S.hostSel.has(a[0])) || b[1] - a[1] || a[0].localeCompare(b[0]));
  return q ? all.filter(([h]) => h.toLowerCase().includes(q)) : all;
}
let hostListTimer = null;
function hostsChanged() {
  if (!$("#hostPop").classList.contains("on")) return;
  clearTimeout(hostListTimer); hostListTimer = setTimeout(renderHostList, 300);
}
function renderHostList() {
  const list = matchedHosts(), shown = list.slice(0, 300);
  $("#hostList").innerHTML = shown.length ? shown.map(([h, c]) =>
    `<label><input type="checkbox" data-h="${esc(h)}" ${S.hostSel.has(h) ? "checked" : ""}><span class="h" title="${esc(h)}">${esc(h)}</span>` +
    `<span class="only" data-only="${esc(h)}">solo</span><span class="c">${c}</span></label>`).join("")
    : '<div class="dim" style="padding:10px 6px;font-size:12px">Sin coincidencias</div>';
  $("#hostInfo").textContent = `${list.length} de ${S.hostCount.size}` + (list.length > 300 ? " (mostrando 300)" : "");
}
$("#hostBtn").onclick = ev => {
  ev.stopPropagation();
  const pop = $("#hostPop"), on = !pop.classList.contains("on");
  pop.classList.toggle("on", on);
  if (on) { renderHostList(); $("#hostQ").focus(); $("#hostQ").select(); }
};
$("#hostQ").addEventListener("input", renderHostList);
$("#hostQ").addEventListener("keydown", ev => {
  if (ev.key === "Enter") { const m = matchedHosts().map(x => x[0]); if (m.length) setHosts([...new Set([...S.hostSel, ...m])]); }
  if (ev.key === "Escape") { $("#hostPop").classList.remove("on"); }
});
$("#hostList").addEventListener("click", ev => {
  const only = ev.target.closest("[data-only]");
  if (only) { ev.preventDefault(); setHosts([only.dataset.only]); return; }
});
$("#hostList").addEventListener("change", ev => {
  const h = ev.target.dataset.h; if (!h) return;
  ev.target.checked ? S.hostSel.add(h) : S.hostSel.delete(h);
  saveHostSel(); hostBtnLabel(); renderSoon();
});
$("#hostMatch").onclick = () => setHosts([...new Set([...S.hostSel, ...matchedHosts().map(x => x[0])])]);
$("#hostClear").onclick = () => { $("#hostQ").value = ""; setHosts([]); };
document.addEventListener("mousedown", ev => { if (!ev.target.closest(".hostpick")) $("#hostPop").classList.remove("on"); });
hostBtnLabel();

loadRules();
connect();
