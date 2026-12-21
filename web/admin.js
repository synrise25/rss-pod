export function setupAdmin({ elements, copy, loadPlayer, onLock, renderEpisodeList }) {
  const adminCopy = copy.lang === "zh-CN" ? {
    title: "播客管理", login: "管理员登录", code: "验证器动态码", hint: "输入验证器中的 6 位动态码，会话有效期 30 分钟。",
    skipped: "最近跳过的内容", skippedEmpty: "最近一周暂无跳过的内容。", refresh: "刷新",
    logout: "退出管理", download: "下载", hide: "隐藏", restore: "恢复显示", hidden: "已隐藏",
    loginError: "动态码无效或已使用，请等待下一组动态码。", rateLimit: "尝试过于频繁，请等待一分钟。",
    expired: "会话已过期，请重新登录。", error: "操作失败，请稍后重试。",
  } : {
    title: "Manage podcasts", login: "Admin login", code: "Authenticator code", hint: "Enter your 6-digit code. Sessions last 30 minutes.",
    skipped: "Recently skipped", skippedEmpty: "No skipped content in the past week.", refresh: "Refresh",
    logout: "Sign out", download: "Download", hide: "Hide", restore: "Restore", hidden: "Hidden",
    loginError: "Invalid or already used code. Wait for the next code.", rateLimit: "Too many attempts. Wait one minute.",
    expired: "Session expired. Please sign in again.", error: "Operation failed. Please try again.",
  };

  let session = null;
  const initialCheck = new AbortController();

  const panel = document.createElement("section");
  panel.className = "admin-panel";
  panel.innerHTML = `<form id="admin-login" class="admin-login">
    <h2>${adminCopy.login}</h2><p>${adminCopy.hint}</p>
    <label for="admin-code">${adminCopy.code}</label>
    <div class="admin-login-controls"><input id="admin-code" name="code" type="text" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required />
    <button type="submit">${adminCopy.login}</button></div>
    </form><p id="admin-message" role="status" aria-live="polite"></p>
    <button id="admin-logout" class="header-button" type="button" hidden>${adminCopy.logout}</button>`;
  elements.dateTabs.before(panel);
  const skipped = document.createElement("details");
  skipped.className = "admin-skipped";
  skipped.hidden = true;
  skipped.innerHTML = `<summary>${adminCopy.skipped}</summary><button type="button">${adminCopy.refresh}</button><p role="status"></p><ul></ul>`;
  panel.after(skipped);
  skipped.addEventListener("toggle", () => { if (skipped.open) loadAdminSkipped(); });
  const logoutButton = panel.querySelector("#admin-logout");
  elements.languageSwitcher.before(logoutButton);
  const form = panel.querySelector("form");
  const message = panel.querySelector("#admin-message");
  const skippedButton = skipped.querySelector("button");
  const skippedList = skipped.querySelector("ul");
  const skippedStatus = skipped.querySelector("p");

  skippedButton.addEventListener("click", loadAdminSkipped);

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    initialCheck.abort();
    const button = form.querySelector("button");
    button.disabled = true;
    try {
      const response = await fetch("/api/v1/admin/login", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code: form.elements.code.value }),
      });
      form.elements.code.value = "";
      if (!response.ok) {
        message.textContent = response.status === 429 ? adminCopy.rateLimit
          : response.status === 401 ? adminCopy.loginError : adminCopy.error;
        return;
      }
      await showPlayer((await response.json()).csrf_token);
    } catch {
      message.textContent = adminCopy.error;
    } finally {
      button.disabled = false;
    }
  });

  logoutButton.addEventListener("click", async () => {
    const active = session;
    if (!active) return;
    try {
      const response = await active.request("/api/v1/admin/logout", { method: "POST" });
      if (active !== session) return;
      if (response.ok) showLogin();
      else message.textContent = adminCopy.error;
    } catch {
      if (active === session) message.textContent = adminCopy.error;
    }
  });

  showLogin();
  restoreSession();
  return renderActions;

  async function restoreSession() {
    const { signal } = initialCheck;
    try {
      const response = await fetch("/api/v1/admin/session", { cache: "no-store", signal });
      if (response.ok) {
        const { csrf_token } = await response.json();
        if (!signal.aborted) await showPlayer(csrf_token);
      } else if (!signal.aborted && response.status !== 401) {
        message.textContent = adminCopy.error;
      }
    } catch {
      if (!signal.aborted) message.textContent = adminCopy.error;
    }
  }

  function setPlayerVisible(visible) {
    panel.classList.toggle("is-authenticated", visible);
    document.body.classList.toggle("admin-authenticated", visible);
    document.body.classList.toggle("admin-locked", !visible);
    if (visible) elements.dateTabs.before(panel);
    else document.querySelector(".app-shell").append(panel);
    for (const element of [elements.dateTabs, elements.sourceFilterSection, elements.episodeRegion, elements.playerDock, logoutButton, skipped]) {
      element.hidden = !visible;
    }
    form.hidden = visible;
  }

  function showLogin(reason = "") {
    if (session) {
      session.controller.abort();
      window.clearInterval(session.timer);
      session = null;
      onLock();
    }
    document.title = adminCopy.title;
    setPlayerVisible(false);
    skipped.open = false;
    skippedList.replaceChildren();
    skippedStatus.textContent = "";
    skippedButton.disabled = false;
    message.textContent = reason;
    form.elements.code.focus();
  }

  async function showPlayer(token) {
    const controller = new AbortController();
    const { signal } = controller;
    // All requests belong to this login. An old 401 must never close a newer session.
    async function request(url, options = {}) {
      const response = await fetch(url, {
        ...options, cache: "no-store", signal,
        headers: { ...options.headers, "X-CSRF-Token": token },
      });
      if (response.status === 401 && !signal.aborted) showLogin(adminCopy.expired);
      return response;
    }
    const timer = window.setInterval(async () => {
      if (document.hidden) return;
      try { await request("/api/v1/admin/session"); } catch { /* Actions also verify the session. */ }
    }, 60_000);
    session = { controller, signal, timer, request, busy: false };
    setPlayerVisible(true);
    message.textContent = "";
    await loadPlayer(session);
  }

  function renderActions(row, episode, title) {
    if (!session) return;
    row.classList.add("admin-episode-row");
    const actions = document.createElement("div");
    actions.className = "admin-episode-actions";
    const downloadLink = document.createElement("a");
    downloadLink.className = "admin-download";
    downloadLink.href = `/api/v1/admin/episodes/${encodeURIComponent(episode.id)}/download`;
    downloadLink.download = "";
    downloadLink.textContent = adminCopy.download;
    downloadLink.setAttribute("aria-label", `${adminCopy.download}: ${episode.title}`);
    const visibilityButton = document.createElement("button");
    visibilityButton.type = "button";
    visibilityButton.className = "admin-visibility";
    row.classList.toggle("is-hidden", episode.hidden);
    visibilityButton.textContent = episode.hidden ? adminCopy.restore : adminCopy.hide;
    visibilityButton.setAttribute("aria-label", `${visibilityButton.textContent}: ${episode.title}`);
    visibilityButton.disabled = session.busy;
    visibilityButton.addEventListener("click", () => setAdminVisibility(episode));
    if (episode.hidden) {
      const badge = document.createElement("span");
      badge.className = "admin-hidden-badge";
      badge.textContent = adminCopy.hidden;
      title.prepend(badge);
    }
    actions.append(downloadLink, visibilityButton);
    row.append(actions);
  }

  async function setAdminVisibility(episode) {
    const active = session;
    if (!active || active.busy) return;
    active.busy = true;
    renderEpisodeList();
    try {
      const response = await active.request(`/api/v1/admin/episodes/${encodeURIComponent(episode.id)}/visibility`, {
        method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ hidden: !episode.hidden }),
      });
      if (!response.ok) throw new Error("visibility request failed");
      const { hidden } = await response.json();
      if (active !== session) return;
      episode.hidden = hidden;
      message.textContent = "";
    } catch {
      if (active === session) message.textContent = adminCopy.error;
    } finally {
      if (active === session) {
        active.busy = false;
        renderEpisodeList();
        const row = [...elements.episodeList.children].find((item) => item.dataset.episodeId === episode.id);
        row?.querySelector(".admin-visibility")?.focus();
      }
    }
  }

  async function loadAdminSkipped() {
    const active = session;
    if (!active || skippedButton.disabled) return;
    skippedButton.disabled = true;
    skippedStatus.textContent = copy.loading;
    try {
      const response = await active.request("/api/v1/admin/skipped");
      if (!response.ok) throw new Error("load skipped content");
      const data = await response.json();
      if (active !== session) return;
      const items = data.episodes.map((episode) => {
        const item = document.createElement("li");
        const title = document.createElement("strong");
        title.textContent = episode.title;
        const reason = document.createElement("p");
        reason.textContent = episode.reason;
        const meta = document.createElement("small");
        meta.textContent = `${episode.source_id} · ${new Date(episode.created_at).toLocaleString(copy.lang)} · ${episode.service || episode.llm_service} / ${episode.model}`;
        item.append(title, reason, meta);
        return item;
      });
      skippedList.replaceChildren(...items);
      skippedStatus.textContent = items.length ? "" : adminCopy.skippedEmpty;
    } catch {
      if (active === session) skippedStatus.textContent = adminCopy.error;
    } finally {
      if (active === session) skippedButton.disabled = false;
    }
  }
}
