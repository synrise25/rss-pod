import { setupAdmin } from "./admin.js";
import { createDateOptions, demoPayload, fetchPlayerData, initialSelection, playableEpisodes } from "./episodes.js";
import { translations } from "./locale.js";
import { attachMediaSession } from "./media-session.js";
import { setupNotice } from "./notice.js";
import { Playback } from "./playback.js";
import { createEpisodeList, updateProgress } from "./player-view.js";
import { readResumeState, readStoredString, writeStorage, RESUME_KEY, SPEED_KEY } from "./preferences.js";

const isAdminPage = /^\/admin(?:\/|$)/.test(window.location.pathname);
const localeKey = (/^(?:\/admin)?\/zh-cn(?:\/|$)/i.test(window.location.pathname) || window.location.pathname === "/admin") ? "zh-CN" : "en";
const copy = translations[localeKey];
const demo = !isAdminPage && new URLSearchParams(window.location.search).get("demo") === "1";

const elements = {
  greeting: document.querySelector("#greeting"),
  languageSwitcher: document.querySelector("#language-switcher"),
  languageLinks: [...document.querySelectorAll("[data-locale]")],
  githubLink: document.querySelector("#github-link"),
  dateTabs: document.querySelector("#date-tabs"),
  noticeRegion: document.querySelector("#notice-region"),
  noticeContent: document.querySelector("#notice-content"),
  noticeDismiss: document.querySelector("#notice-dismiss"),
  sourceFilterSection: document.querySelector("#source-filter-section"),
  sourceFilterLabel: document.querySelector("#source-filter-label"),
  sourceFilters: document.querySelector("#source-filters"),
  episodeRegion: document.querySelector("#episode-region"),
  episodeList: document.querySelector("#episode-list"),
  statusMessage: document.querySelector("#status-message"),
  rowTemplate: document.querySelector("#episode-row-template"),
  audio: document.querySelector("#audio"),
  playToggle: document.querySelector("#play-toggle"),
  previousButton: document.querySelector("#previous-button"),
  nextButton: document.querySelector("#next-button"),
  nowPlayingTitle: document.querySelector("#now-playing-title"),
  nowPlayingSource: document.querySelector("#now-playing-source"),
  progress: document.querySelector("#progress"),
  elapsedTime: document.querySelector("#elapsed-time"),
  remainingTime: document.querySelector("#remaining-time"),
  playerDock: document.querySelector("#player-dock"),
  nowPlayingLabel: document.querySelector("#now-playing-label"),
  speedLabel: document.querySelector("#speed-label"),
  speedLegend: document.querySelector("#speed-legend"),
  speedButtons: [...document.querySelectorAll("[data-speed]")],
};

const state = {
  status: "loading",
  sources: [],
  episodes: [],
  dateOptions: createDateOptions(copy),
  activeDate: null,
  activeSource: "all",
};

const player = new Playback(elements.audio, {
  onSelect: showEpisode,
  onPlayingChange: updatePlayback,
  onProgress: () => updateProgress(elements),
  saveResume: demo ? null : (point) => writeStorage(RESUME_KEY, JSON.stringify(point)),
});
const list = createEpisodeList(elements, player, copy, sourceName);
const setNowPlaying = attachMediaSession(player);

applyLocale();
updateGreeting();
window.addEventListener("resize", fitDateTabs);
document.fonts?.ready.then(fitDateTabs);
window.setInterval(updateGreeting, 60_000);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) updateGreeting();
});

bindPlayerEvents();
renderSpeed();
setupNotice(elements);
const renderActions = isAdminPage
  ? setupAdmin({ elements, copy, loadPlayer, onLock: resetPlayer, renderEpisodeList })
  : null;
if (!isAdminPage) loadPlayer();

async function loadPlayer(session) {
  state.status = "loading";
  setStatus(copy.loading);
  try {
    const payload = demo ? demoPayload(copy) : await fetchPlayerData(copy, { session });
    if (session?.signal.aborted) return;
    state.sources = payload.sources;
    state.episodes = playableEpisodes(payload.episodes, copy);
    state.dateOptions = payload.dateOptions;
    state.status = "ready";
  } catch (error) {
    if (session?.signal.aborted) return;
    console.error("load player", error);
    state.status = "error";
  }
  const initial = initialSelection(state.episodes, state.dateOptions, demo ? null : readResumeState());
  state.activeDate = initial?.episode.dayKey ?? state.dateOptions[0].key;
  renderAll();
  if (initial) player.selectEpisode(initial.episode, { resumeAt: initial.resumeAt });
}

function resetPlayer() {
  player.reset();
  setNowPlaying(null);
  state.episodes = [];
  state.sources = [];
  state.activeSource = "all";
  elements.dateTabs.replaceChildren();
  elements.sourceFilters.replaceChildren();
  list.render();
  elements.nowPlayingTitle.textContent = copy.chooseEpisode;
  elements.nowPlayingSource.textContent = "";
  elements.playToggle.disabled = true;
  elements.progress.disabled = true;
  updateProgress(elements);
}

function showEpisode(episode) {
  document.title = episode.title;
  elements.nowPlayingTitle.textContent = episode.title;
  elements.nowPlayingSource.textContent = sourceName(episode.sourceID);
  elements.playToggle.disabled = false;
  elements.progress.disabled = false;
  setNowPlaying(episode, elements.nowPlayingSource.textContent, copy.mediaAlbum);
  updatePlayback();
}

function updatePlayback() {
  list.updatePlayback();
  scrollCurrentEpisodeIntoView();
}

function renderEpisodeList() {
  player.setQueue(visibleEpisodes());
  list.render(renderActions);
  if (state.status === "error") setStatus(copy.loadError);
  else setStatus(player.queue.length ? "" : copy.empty);
}

function renderAll() {
  renderDateTabs();
  renderSourceFilters();
  renderEpisodeList();
}

function renderDateTabs() {
  elements.dateTabs.replaceChildren();
  for (const option of state.dateOptions) {
    const button = document.createElement("button");
    button.className = "date-tab";
    button.type = "button";
    button.role = "tab";
    button.dataset.date = option.key;
    button.setAttribute("aria-selected", String(state.activeDate === option.key));

    const label = document.createElement("span");
    const relativeLabel = document.createElement("span");
    relativeLabel.className = "date-relative-label";
    relativeLabel.textContent = option.relativeLabel;
    const compactLabel = document.createElement("span");
    compactLabel.className = "date-relative-compact";
    compactLabel.textContent = option.compactLabel;
    const monthDay = document.createElement("span");
    monthDay.className = "date-month-day";
    monthDay.textContent = ` ${option.monthDay}`;
    label.append(relativeLabel, compactLabel, monthDay);
    const count = document.createElement("span");
    count.className = "date-count";
    const total = countEpisodesForDate(option.key);
    count.textContent = String(total);
    count.setAttribute("aria-label", copy.episodeCount(total));
    button.setAttribute("aria-label", `${option.relativeLabel} ${option.monthDay}, ${copy.episodeCount(total)}`);
    button.append(label, count);

    button.addEventListener("click", () => {
      state.activeDate = option.key;
      renderAll();
    });
    elements.dateTabs.append(button);
  }
  fitDateTabs();
}

function fitDateTabs() {
  if (!elements.dateTabs.children.length || !elements.dateTabs.clientWidth) return;
  // Keep the full dates until their actual text and counts no longer fit.
  for (const density of ["full", "compact", "short"]) {
    elements.dateTabs.dataset.density = density;
    const buttonsFit = [...elements.dateTabs.children].every((button) => button.scrollWidth <= button.clientWidth + 1);
    if (buttonsFit && elements.dateTabs.scrollWidth <= elements.dateTabs.clientWidth + 1) break;
  }
}

function renderSourceFilters() {
  elements.sourceFilters.replaceChildren();
  const sources = [{ id: "all", name: copy.allSources }, ...state.sources];
  for (const source of sources) {
    const button = document.createElement("button");
    button.className = "source-filter";
    button.type = "button";
    button.textContent = source.name;
    button.dataset.source = source.id;
    button.setAttribute("aria-pressed", String(state.activeSource === source.id));
    button.addEventListener("click", () => {
      state.activeSource = source.id;
      renderSourceFilters();
      renderEpisodeList();
    });
    elements.sourceFilters.append(button);
  }
}

function bindPlayerEvents() {
  elements.playToggle.addEventListener("click", () => player.toggle());
  elements.previousButton.addEventListener("click", () => player.moveInQueue(-1));
  elements.nextButton.addEventListener("click", () => player.moveInQueue(1));
  elements.progress.addEventListener("input", () => {
    if (!Number.isFinite(elements.audio.duration)) return;
    elements.audio.currentTime = (Number(elements.progress.value) / 100) * elements.audio.duration;
  });
  const savedSpeed = demo ? 1 : Number(readStoredString(SPEED_KEY));
  for (const button of elements.speedButtons) {
    const speed = Number(button.dataset.speed);
    if (speed === savedSpeed) player.setSpeed(speed);
    button.addEventListener("click", () => {
      player.setSpeed(speed);
      if (!demo) writeStorage(SPEED_KEY, String(speed));
      renderSpeed();
    });
  }
}

function renderSpeed() {
  for (const button of elements.speedButtons) {
    button.setAttribute("aria-pressed", String(Number(button.dataset.speed) === player.speed));
  }
}

function scrollCurrentEpisodeIntoView() {
  window.requestAnimationFrame(() => {
    const row = elements.episodeList.children[player.index];
    if (!row) return;
    const listRect = elements.episodeList.getBoundingClientRect();
    const rowRect = row.getBoundingClientRect();
    if (rowRect.top >= listRect.top && rowRect.bottom <= listRect.bottom) return;
    const top =
      elements.episodeList.scrollTop +
      rowRect.top -
      listRect.top -
      (elements.episodeList.clientHeight - rowRect.height) / 2;
    // Switching sources triggers both a list render and an audio `play` event.
    // Assigning scrollTop directly keeps the final position deterministic even
    // when those updates happen within the same frame.
    elements.episodeList.scrollTop = Math.max(0, top);
  });
}

function visibleEpisodes() {
  return state.episodes.filter(
    (episode) =>
      episode.dayKey === state.activeDate &&
      (state.activeSource === "all" || episode.sourceID === state.activeSource),
  );
}

function countEpisodesForDate(key) {
  return state.episodes.filter((episode) => episode.dayKey === key).length;
}

function sourceName(sourceID) {
  return state.sources.find((source) => source.id === sourceID)?.name || sourceID;
}

function applyLocale() {
  document.documentElement.lang = copy.lang;
  document.title = copy.documentTitle;
  elements.languageSwitcher.setAttribute("aria-label", copy.languageLabel);
  elements.githubLink.setAttribute("aria-label", copy.githubLabel);
  elements.githubLink.title = copy.githubLabel;
  elements.dateTabs.setAttribute("aria-label", copy.dateTabsLabel);
  elements.noticeRegion.setAttribute("aria-label", copy.noticeLabel);
  elements.noticeDismiss.setAttribute("aria-label", copy.dismissNotice);
  elements.noticeDismiss.title = copy.dismissNotice;
  elements.sourceFilterSection.setAttribute("aria-label", copy.sourceSectionLabel);
  elements.sourceFilterLabel.textContent = copy.sourceFilterLabel;
  elements.episodeRegion.setAttribute("aria-label", copy.episodeRegionLabel);
  elements.playerDock.setAttribute("aria-label", copy.playerLabel);
  elements.playToggle.setAttribute("aria-label", copy.play);
  elements.previousButton.setAttribute("aria-label", copy.previous);
  elements.nextButton.setAttribute("aria-label", copy.next);
  elements.nowPlayingLabel.textContent = copy.nowPlaying;
  elements.nowPlayingTitle.textContent = copy.chooseEpisode;
  elements.progress.setAttribute("aria-label", copy.progressLabel);
  elements.speedLabel.textContent = copy.speedLabel;
  elements.speedLegend.textContent = copy.playbackSpeed;
  elements.statusMessage.textContent = copy.loading;

  for (const link of elements.languageLinks) {
    const selected = link.dataset.locale === localeKey;
    if (selected) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
    const targetPath = link.dataset.locale === "zh-CN" ? "/zh-cn" : "/en";
    link.href = `${isAdminPage ? "/admin" : ""}${targetPath}${window.location.search}${window.location.hash}`;
  }
}

function updateGreeting() {
  const hour = new Date().getHours();
  let greeting = copy.greetings[3];
  if (hour >= 5 && hour < 11) greeting = copy.greetings[0];
  else if (hour >= 11 && hour < 14) greeting = copy.greetings[1];
  else if (hour >= 14 && hour < 18) greeting = copy.greetings[2];
  elements.greeting.textContent = isAdminPage ? (localeKey === "zh-CN" ? "播客管理" : "Manage podcasts") : copy.greeting(greeting);
}

function setStatus(message) {
  elements.statusMessage.textContent = message;
  elements.statusMessage.hidden = message === "";
}
