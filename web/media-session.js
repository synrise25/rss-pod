const MEDIA_ARTWORK = [
  { src: "/icons/favicon.png", sizes: "64x64", type: "image/png" },
  { src: "/icons/apple-touch-icon.png", sizes: "180x180", type: "image/png" },
];
const DEFAULT_SEEK_OFFSET = 10;

// WebKit must keep native transport ownership. Other clients may implement
// metadata, actions and position updates independently.
export function attachMediaSession(player, browser = window) {
  const { audio } = player;
  for (const event of ["play", "pause"]) {
    audio.addEventListener(event, () => {
      updateMediaSessionPlaybackState();
      updateMediaSessionPosition();
    });
  }
  for (const event of ["loadedmetadata", "durationchange", "timeupdate", "seeked", "ratechange"]) {
    audio.addEventListener(event, () => updateMediaSessionPosition());
  }
  return setNowPlaying;

  function setNowPlaying(episode, artist, album) {
    clearMediaSessionPosition();
    const mediaSession = browser.navigator.mediaSession;
    if (!mediaSession) return;

    if (!episode) {
      try { mediaSession.metadata = null; } catch { /* Partial Media Session implementation. */ }
      return;
    }

    // Some embedded and in-car browsers implement the Media Session actions
    // without exposing MediaMetadata. Keep every capability independently
    // detectable so those browsers still receive transport and seek controls.
    const metadata = {
      title: episode.title,
      artist,
      album,
      artwork: MEDIA_ARTWORK,
    };
    try {
      mediaSession.metadata =
        typeof browser.MediaMetadata === "function" ? new browser.MediaMetadata(metadata) : metadata;
    } catch {
      // document.title remains a useful metadata fallback for partial clients.
    }

    registerMediaSessionActions();
    updateMediaSessionPlaybackState();
    updateMediaSessionPosition(episode.durationSeconds);
  }

  function registerMediaSessionActions() {
    const mediaSession = browser.navigator.mediaSession;
    if (!mediaSession || typeof mediaSession.setActionHandler !== "function") return;
    const native = useNativeMediaSessionControls();
    const handlers = {
      // Safari must retain the element's native transport handlers. Its DOM
      // Media Session and the element have separate platform playback states.
      play: native ? null : () => player.play(),
      pause: native ? null : () => audio.pause(),
      previoustrack: () => player.moveInQueue(-1),
      nexttrack: () => player.moveInQueue(1),
      seekbackward: (details) => seekBy(-(details.seekOffset || DEFAULT_SEEK_OFFSET)),
      seekforward: (details) => seekBy(details.seekOffset || DEFAULT_SEEK_OFFSET),
      seekto: (details) => seekTo(details.seekTime, details.fastSeek),
    };
    for (const [action, handler] of Object.entries(handlers)) {
      try {
        mediaSession.setActionHandler(action, handler);
      } catch {
        // Some in-car browsers expose Media Session but only support a subset.
      }
    }
  }

  function useNativeMediaSessionControls() {
    const agent = browser.navigator.userAgent || "";
    return /AppleWebKit\//.test(agent) && !/(?:Chrome|Chromium|Edg|OPR)\/|Android/.test(agent);
  }

  function updateMediaSessionPlaybackState() {
    // Let WebKit derive transport state from the single media element rather
    // than starting a competing DOM Media Session platform session.
    if (useNativeMediaSessionControls()) return;
    const mediaSession = browser.navigator.mediaSession;
    if (!mediaSession || !("playbackState" in mediaSession)) return;
    try {
      mediaSession.playbackState = audio.paused || audio.ended ? "paused" : "playing";
    } catch {
      // Playback remains controlled by the media element on partial clients.
    }
  }

  function updateMediaSessionPosition(fallbackDuration = null) {
    const mediaSession = browser.navigator.mediaSession;
    if (!mediaSession || typeof mediaSession.setPositionState !== "function") return;

    const audioDuration = audio.duration;
    const duration =
      Number.isFinite(audioDuration) && audioDuration > 0 ? audioDuration : fallbackDuration;
    if (!Number.isFinite(duration) || duration <= 0) return;

    const currentTime = Number.isFinite(audio.currentTime) ? audio.currentTime : 0;
    const playbackRate =
      Number.isFinite(audio.playbackRate) && audio.playbackRate > 0
        ? audio.playbackRate
        : 1;
    try {
      mediaSession.setPositionState({
        duration,
        playbackRate,
        position: Math.min(duration, Math.max(0, currentTime)),
      });
    } catch {
      // Invalid or stale media state should not interrupt playback.
    }
  }

  function clearMediaSessionPosition() {
    const mediaSession = browser.navigator.mediaSession;
    if (!mediaSession || typeof mediaSession.setPositionState !== "function") return;
    try {
      mediaSession.setPositionState();
    } catch {
      // Older clients may not support clearing position state.
    }
  }

  function seekBy(offset) {
    if (!Number.isFinite(offset)) return;
    seekTo(audio.currentTime + offset);
  }

  function seekTo(time, fastSeek = false) {
    const duration = audio.duration;
    if (!Number.isFinite(time) || !Number.isFinite(duration) || duration <= 0) return;
    const target = Math.min(duration, Math.max(0, time));
    try {
      if (fastSeek && typeof audio.fastSeek === "function") audio.fastSeek(target);
      else audio.currentTime = target;
    } catch {
      // Ignore seek requests that the current media resource cannot satisfy.
    }
  }

}
