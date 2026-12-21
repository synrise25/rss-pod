// A single audio element owns playback and the native Now Playing session.
// Only the next episode's bytes can be downloaded in the background.
export class Playback {
  constructor(audio, { onSelect, onPlayingChange, onProgress, saveResume, browser = window } = {}) {
    this.audio = audio;
    this.browser = browser;
    this.onSelect = onSelect;
    this.onPlayingChange = onPlayingChange;
    this.onProgress = onProgress;
    this.saveResume = saveResume;
    this.queue = [];
    this.current = null;
    this.nextAudio = null;
    this.activeAudioObjectURL = null;
    this.speed = 1;
  }

  get index() {
    return this.queue.findIndex((episode) => episode.id === this.current?.id);
  }

  setQueue(episodes) {
    this.queue = episodes;
    this.updateNextAudio();
  }

  moveInQueue(offset) {
    const index = this.index;
    const target = this.queue[index < 0 ? 0 : index + offset];
    if (target) this.selectEpisode(target, { autoplay: true });
  }

  toggle(episode = this.current) {
    if (!episode) return;
    if (episode.id !== this.current?.id) this.selectEpisode(episode, { autoplay: true });
    else if (this.audio.paused) this.play();
    else this.audio.pause();
  }

  async play() {
    try {
      this.audio.preload = "auto";
      await this.audio.play();
    } catch (error) {
      // Switching episodes interrupts an outstanding play request.
      if (error.name !== "AbortError") console.error("play audio", error);
    }
  }

  setSpeed(speed) {
    // Some embedded players reset the rate on load.
    this.speed = speed;
    this.audio.defaultPlaybackRate = speed;
    this.audio.playbackRate = speed;
  }

  selectEpisode(episode, { autoplay = false, resumeAt = 0 } = {}) {
    const preload = this.nextAudio;
    const cached = preload?.status === "ready" && matchesAudio(preload.episode, episode)
      ? preload.objectURL : null;
    // Transfer ownership of a completed download without revoking its URL.
    if (cached) this.nextAudio = null;
    else this.clearNextAudio();
    const previousURL = this.activeAudioObjectURL;
    this.activeAudioObjectURL = cached;
    this.current = episode;
    this.bindAudioEvents(episode, autoplay, resumeAt);
    this.audio.defaultPlaybackRate = this.speed;
    this.audio.preload = autoplay ? "auto" : "metadata";
    this.audio.src = cached || episode.audioURL;
    this.audio.load();
    if (previousURL) this.browser.URL.revokeObjectURL(previousURL);
    this.setSpeed(this.speed);
    this.onSelect?.(episode);
    this.onProgress?.();
    if (autoplay) this.play();
  }

  // A selection owns its resume point, write throttle and Blob fallback.
  // Aborting its listeners also removes any pending metadata callback.
  bindAudioEvents(episode, autoplay, resumeAt) {
    this.events?.abort();
    this.events = new AbortController();
    const { audio } = this;
    const on = (event, handler) => audio.addEventListener(event, handler, { signal: this.events.signal });
    let lastPersistSecond = -1;
    const onPlayback = () => {
      autoplay = !audio.paused;
      this.onPlayingChange?.(autoplay);
    };
    on("play", onPlayback);
    on("pause", onPlayback);
    on("ended", () => this.moveInQueue(1));
    on("loadedmetadata", () => {
      this.setSpeed(this.speed);
      if (resumeAt > 0) {
        audio.currentTime = Math.min(resumeAt, Math.max(0, audio.duration - 1));
        resumeAt = 0;
      }
      this.onProgress?.();
    });
    on("durationchange", () => this.onProgress?.());
    on("timeupdate", () => {
      this.onProgress?.();
      const second = Math.floor(audio.currentTime || 0);
      if (resumeAt > 0 || second === lastPersistSecond || second % 5 !== 0) return;
      lastPersistSecond = second;
      this.saveResume?.({ episodeID: episode.id, currentTime: second });
    });
    for (const event of ["progress", "canplaythrough", "suspend", "playing", "timeupdate"]) {
      on(event, () => this.updateNextAudio());
    }
    on("waiting", () => {
      if (this.nextAudio?.status === "loading") this.clearNextAudio();
    });
    on("error", () => {
      this.clearNextAudio();
      // CSP or the decoder can reject Blob playback. Retry the original URL
      // once with the most recent play/pause intent and seek position.
      if (this.activeAudioObjectURL) {
        this.selectEpisode(episode, { autoplay, resumeAt: resumeAt || audio.currentTime });
      }
    });
  }

  reset() {
    this.events?.abort();
    this.audio.pause();
    this.clearNextAudio();
    this.audio.removeAttribute("src");
    this.audio.load();
    if (this.activeAudioObjectURL) this.browser.URL.revokeObjectURL(this.activeAudioObjectURL);
    this.activeAudioObjectURL = null;
    this.queue = [];
    this.current = null;
  }

  clearNextAudio() {
    const preload = this.nextAudio;
    if (!preload) return;
    preload.controller.abort();
    if (preload.objectURL) this.browser.URL.revokeObjectURL(preload.objectURL);
    this.nextAudio = null;
  }

  updateNextAudio() {
    const index = this.index;
    const next = index < 0 ? null : this.queue[index + 1];
    const previous = this.nextAudio?.episode;
    if (previous && !matchesAudio(previous, next)) this.clearNextAudio();
    if (!next || this.nextAudio) return;
    const { audio } = this;
    // canplaythrough is an estimate. Wait for a continuous full buffer.
    if (audio.paused || audio.ended || audio.error || !isAudioFullyBuffered(audio)) return;
    const preload = { episode: next, controller: new AbortController(), status: "loading" };
    this.nextAudio = preload;
    return this.downloadNextAudio(preload);
  }

  async downloadNextAudio(preload) {
    try {
      const response = await this.browser.fetch(preload.episode.audioURL, { signal: preload.controller.signal });
      if (!response.ok) return;
      const blob = await response.blob();
      if (this.nextAudio !== preload || !blob.size) return;
      this.nextAudio = { ...preload, status: "ready", objectURL: this.browser.URL.createObjectURL(blob) };
    } catch {
      // A blocked download leaves the original URL available for playback.
    } finally {
      // Remember failures until the queue changes, even across buffering events.
      if (this.nextAudio === preload) this.nextAudio = { ...preload, status: "failed" };
    }
  }
}

function matchesAudio(episode, other) {
  return episode.id === other?.id && episode.audioURL === other?.audioURL;
}

function isAudioFullyBuffered(audio) {
  return Number.isFinite(audio.duration) && audio.duration > 0 &&
    audio.buffered.length === 1 && audio.buffered.start(0) <= 0.05 &&
    audio.buffered.end(0) >= audio.duration - 0.05;
}
