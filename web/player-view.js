// Playback changes update the dock and at most two rows. Leave the focused
// button in the DOM while the user plays, pauses or switches episodes.
export function createEpisodeList(elements, player, copy, sourceName) {
  const { episodeList, playToggle, rowTemplate } = elements;
  let currentRow = null;

  function updateRow(row, current, playing) {
    row.classList.toggle("is-current", current);
    row.classList.toggle("is-playing", playing);
    const title = row.querySelector(".episode-title").title;
    const label = playing ? copy.pauseEpisode(title) : copy.playEpisode(title);
    row.setAttribute("aria-label", label);
    row.querySelector(".episode-play-button").setAttribute("aria-label", label);
  }

  function updatePlayback() {
    const playing = !!player.current && !player.audio.paused;
    playToggle.classList.toggle("is-playing", playing);
    playToggle.setAttribute("aria-label", playing ? copy.pause : copy.play);

    const index = player.index;
    const row = episodeList.children[index];
    if (currentRow && currentRow !== row) updateRow(currentRow, false, false);
    currentRow = row;
    if (row) updateRow(row, true, playing);
    elements.previousButton.disabled = index <= 0;
    elements.nextButton.disabled = index < 0 || index >= player.queue.length - 1;
  }

  function render(renderActions) {
    const previousScrollTop = episodeList.scrollTop;
    const fragment = episodeList.ownerDocument.createDocumentFragment();
    for (const episode of player.queue) {
      const row = rowTemplate.content.firstElementChild.cloneNode(true);
      row.dataset.episodeId = episode.id;
      row.tabIndex = 0;
      const toggle = () => player.toggle(episode);
      row.querySelector(".episode-play-button").addEventListener("click", toggle);
      row.addEventListener("click", (event) => {
        if (!event.target.closest("button, a, input")) toggle();
      });
      row.addEventListener("keydown", (event) => {
        if (event.target !== row || (event.key !== "Enter" && event.key !== " ")) return;
        event.preventDefault();
        toggle();
      });
      row.querySelector(".episode-source").textContent = sourceName(episode.sourceID);
      const title = row.querySelector(".episode-title");
      title.textContent = episode.title;
      title.title = episode.title;
      renderEpisodeDuration(row.querySelector(".episode-time"), episode.durationSeconds, copy);
      updateRow(row, false, false);
      renderActions?.(row, episode, title);
      fragment.append(row);
    }
    currentRow = null;
    episodeList.replaceChildren(fragment);
    episodeList.scrollTop = previousScrollTop;
    updatePlayback();
  }

  return { render, updatePlayback };
}

function renderEpisodeDuration(element, durationSeconds, copy) {
  if (!Number.isFinite(durationSeconds) || durationSeconds <= 0) {
    element.textContent = "--:--";
    element.removeAttribute("datetime");
    element.setAttribute("aria-label", copy.durationUnavailable);
    return;
  }
  element.textContent = formatDuration(Math.round(durationSeconds));
  element.dateTime = `PT${Math.round(durationSeconds)}S`;
  element.setAttribute("aria-label", copy.durationLabel(element.textContent));
}

function formatDuration(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return "0:00";
  const whole = Math.floor(seconds);
  const minutes = Math.floor(whole / 60);
  return `${minutes}:${String(whole % 60).padStart(2, "0")}`;
}

export function updateProgress(elements) {
  const duration = elements.audio.duration;
  const current = elements.audio.currentTime || 0;
  if (!Number.isFinite(duration) || duration <= 0) {
    elements.progress.value = "0";
    elements.progress.style.setProperty("--progress-value", "0%");
    elements.elapsedTime.textContent = formatDuration(current);
    elements.remainingTime.textContent = "--:--";
    return;
  }
  const progress = Math.min(100, Math.max(0, (current / duration) * 100));
  elements.progress.value = String(progress);
  elements.progress.style.setProperty("--progress-value", `${progress}%`);
  elements.elapsedTime.textContent = formatDuration(current);
  elements.remainingTime.textContent = `-${formatDuration(Math.max(0, duration - current))}`;
}
