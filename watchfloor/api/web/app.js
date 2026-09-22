const state = {
  health: null,
  me: null,
  alerts: [],
  selected: null,
  cameras: [],
  tileIds: [],
  tiles: [],
  timer: null,
  frameTimer: null,
  watchChain: Promise.resolve(),
};

const $ = (sel) => document.querySelector(sel);

async function boot() {
  state.health = await (await fetch("/api/v1/health")).json();
  const blurb = $("#login-blurb");
  blurb.textContent = state.health.deployment + ". Ranked detections from Axis Object Analytics. Nothing is suppressed.";
  const box = $("#logins");
  box.replaceChildren();
  for (const d of state.health.dispatchers || []) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = d.name;
    button.addEventListener("click", () => signIn(d.token));
    box.append(button);
  }
  const me = await fetch("/api/v1/me");
  if (me.ok) {
    enter(await me.json());
  }
}

async function signIn(token) {
  const res = await fetch("/api/v1/session", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token }),
  });
  if (!res.ok) {
    $("#login-blurb").textContent = "That token is not a dispatcher on this floor.";
    return;
  }
  enter(await res.json());
}

function enter(me) {
  state.me = me;
  $("#login").classList.add("hidden");
  $("#app").classList.remove("hidden");
  $("#deployment").textContent = state.health.deployment || "Watchfloor";
  $("#who").textContent = me.name;
  const banner = $("#reasoner-banner");
  if (state.health.reasoner === "demo") {
    banner.textContent = "Demonstration ranker is on. Sentences are not from the vision model. A failed rank stays in the queue unranked.";
    banner.classList.remove("hidden");
  } else if (state.health.reasoner === "off") {
    banner.textContent = "Vision ranker is off. Detections stay unranked until a model is configured.";
    banner.classList.remove("hidden");
  } else {
    banner.classList.add("hidden");
  }
  loadFloor();
  if (state.timer) clearInterval(state.timer);
  state.timer = setInterval(refreshAlerts, 2000);
}

async function loadFloor() {
  const res = await fetch("/api/v1/cameras");
  const body = await res.json();
  state.cameras = body.cameras || [];
  const defaults = state.cameras.filter((c) => c.defaultWall).map((c) => c.id);
  await watch(defaults.length ? defaults : state.cameras.slice(0, 16).map((c) => c.id), "lowres");
  await refreshAlerts();
}

function watch(ids, profile) {
  const run = state.watchChain.then(() => watchNow(ids, profile));
  state.watchChain = run.catch(() => {});
  return run;
}

async function watchNow(ids, profile) {
  if (state.tileIds.length) {
    await fetch("/api/v1/wall/release", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ cameraIds: state.tileIds }),
    });
  }
  const res = await fetch("/api/v1/wall/watch", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ cameraIds: ids, profile }),
  });
  if (!res.ok) return;
  const body = await res.json();
  state.tileIds = ids.slice();
  state.tiles = body.tiles || [];
  renderUplinks(body.uplinks || []);
  renderTiles();
  scheduleFrames();
}

function renderUplinks(uplinks) {
  const granted = uplinks.reduce((sum, u) => sum + u.granted, 0);
  const paused = uplinks.reduce((sum, u) => sum + u.paused, 0);
  const used = uplinks.reduce((sum, u) => sum + u.liveUsedKbps, 0);
  const text = granted + " live · " + paused + " paused · " + (used / 1000).toFixed(1) + " Mbps of site uplink";
  $("#uplink-summary").textContent = text;
}

function renderTiles() {
  const root = $("#tiles");
  root.replaceChildren();
  for (const tile of state.tiles) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "tile " + tile.profile;
    button.dataset.id = tile.cameraId;
    const img = document.createElement("img");
    img.alt = "";
    img.src = frameURL(tile);
    const meta = document.createElement("div");
    meta.className = "tile-meta";
    const name = document.createElement("strong");
    name.textContent = tile.name;
    const sub = document.createElement("span");
    sub.textContent = tile.profile === "paused" ? (tile.note || "paused") : tile.siteName + " · " + tile.profile;
    meta.append(name, sub);
    button.append(img, meta);
    button.addEventListener("click", () => toggleInspect(tile.cameraId, tile.profile));
    root.append(button);
  }
}

function frameURL(tile) {
  return tile.mediaUrl + "?t=" + Date.now();
}

function scheduleFrames() {
  if (state.frameTimer) clearInterval(state.frameTimer);
  state.frameTimer = setInterval(() => {
    for (const img of document.querySelectorAll(".tile img")) {
      const tile = state.tiles.find((t) => t.cameraId === img.parentElement.dataset.id);
      if (!tile || tile.profile === "paused") continue;
      img.src = frameURL(tile);
    }
  }, 1200);
}

async function toggleInspect(cameraId, profile) {
  const next = profile === "fullres" ? "lowres" : "fullres";
  const res = await fetch("/api/v1/wall/watch", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ cameraIds: [cameraId], profile: next }),
  });
  if (!res.ok) return;
  const wall = await (await fetch("/api/v1/wall")).json();
  state.tiles = wall.tiles || [];
  renderUplinks(wall.uplinks || []);
  renderTiles();
}

async function refreshAlerts() {
  const res = await fetch("/api/v1/alerts");
  if (res.status === 401) {
    signOut();
    return;
  }
  if (!res.ok) return;
  const body = await res.json();
  state.alerts = body.alerts || [];
  $("#queue-count").textContent = state.alerts.length + " open";
  renderQueue();
  if (state.selected) renderDetail();
}

function renderQueue() {
  const root = $("#queue");
  root.replaceChildren();
  if (!state.alerts.length) {
    const empty = document.createElement("p");
    empty.className = "muted";
    empty.style.padding = "12px";
    empty.textContent = "No open detections.";
    root.append(empty);
    return;
  }
  for (const alert of state.alerts) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "alert sev-" + alert.severity + (alert.id === state.selected ? " selected" : "");
    const pip = document.createElement("span");
    pip.className = "pip";
    const body = document.createElement("div");
    const top = document.createElement("div");
    top.className = "alert-top";
    const sev = document.createElement("span");
    sev.textContent = alert.status === "rank_failed" ? "unranked · rank failed" : alert.severity + (alert.escalated ? " · raised" : "");
    const when = document.createElement("span");
    when.className = "mono";
    when.textContent = alert.localTime || clock(alert.occurredAt);
    top.append(sev, when);
    const line = document.createElement("p");
    line.textContent = alert.reason || alert.rankError || "Unranked detection.";
    const where = document.createElement("div");
    where.className = "where";
    where.textContent = alert.tenantName + " · " + alert.siteName + " · " + alert.cameraName;
    body.append(top, line, where);
    button.append(pip, body);
    button.addEventListener("click", () => {
      state.selected = alert.id;
      renderQueue();
      renderDetail();
    });
    root.append(button);
  }
}

function renderDetail() {
  const alert = state.alerts.find((a) => a.id === state.selected);
  const root = $("#detail");
  if (!alert) {
    root.classList.add("hidden");
    return;
  }
  root.classList.remove("hidden");
  root.replaceChildren();
  const visual = document.createElement("div");
  if (alert.clipUrl) {
    const img = document.createElement("img");
    img.alt = "Working clip from " + alert.cameraName;
    img.src = alert.clipUrl;
    visual.append(img);
  } else {
    const missing = document.createElement("p");
    missing.className = "degraded";
    missing.textContent = "No working clip. The camera SD recording is unchanged.";
    visual.append(missing);
  }
  const note = document.createElement("p");
  note.className = "evidence";
  note.textContent = "Working copy for triage. The system of record is the camera SD card.";
  visual.append(note);

  const copy = document.createElement("div");
  const kicker = document.createElement("div");
  kicker.className = "kicker sev-" + alert.severity;
  kicker.textContent = (alert.severity || "unranked") + " · " + alert.objectClass + " · " + (alert.scenario || "detection");
  const headline = document.createElement("h3");
  headline.textContent = alert.reason || "Unranked. Dispatchers still have this detection.";
  copy.append(kicker, headline);
  if (alert.rankError) {
    const fail = document.createElement("p");
    fail.className = "degraded";
    fail.textContent = alert.rankError;
    copy.append(fail);
  }
  if (alert.escalated && alert.confidence != null) {
    const policy = document.createElement("p");
    policy.className = "policy";
    policy.textContent = "Raised from " + alert.proposedSeverity + " because confidence was " + Number(alert.confidence).toFixed(2) + ".";
    copy.append(policy);
  }
  const meta = document.createElement("p");
  meta.className = "meta-line";
  meta.textContent = [alert.tenantName, alert.siteName, alert.cameraName, alert.localTime, alert.expectation].filter(Boolean).join(" · ");
  const recent = document.createElement("p");
  recent.className = "meta-line";
  recent.textContent = alert.recentSummary || "";
  const actions = document.createElement("div");
  actions.className = "detail-actions";
  for (const action of [["acknowledge", "Acknowledge"], ["dispatch", "Dispatch"], ["close", "Close"]]) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = action[1];
    button.addEventListener("click", () => dispose(alert.id, action[0]));
    actions.append(button);
  }
  copy.append(meta, recent, actions);
  root.append(visual, copy);
}

async function dispose(id, action) {
  const res = await fetch("/api/v1/alerts/" + id + "/disposition", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action }),
  });
  if (!res.ok) return;
  if (action === "close") state.selected = null;
  await refreshAlerts();
}

function clock(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toISOString().slice(11, 16) + "Z";
}

async function signOut() {
  await state.watchChain.catch(() => {});
  clearInterval(state.timer);
  clearInterval(state.frameTimer);
  state.tileIds = [];
  state.tiles = [];
  state.me = null;
  state.selected = null;
  await fetch("/api/v1/session", { method: "DELETE" });
  $("#app").classList.add("hidden");
  $("#login").classList.remove("hidden");
}

$("#token-form").addEventListener("submit", (event) => {
  event.preventDefault();
  signIn($("#token").value.trim());
});
$("#sign-out").addEventListener("click", signOut);
$("#default-wall").addEventListener("click", () => {
  const ids = state.cameras.filter((c) => c.defaultWall).map((c) => c.id);
  watch(ids, "lowres");
});
$("#prairie-wall").addEventListener("click", () => {
  const ids = state.cameras.filter((c) => c.siteName === "Prairie Cellular Yard").map((c) => c.id);
  watch(ids, "lowres");
});

boot();
