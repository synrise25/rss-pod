export const SPEED_KEY = "rss-pod.player-speed";
export const RESUME_KEY = "rss-pod.resume-state";

export function readResumeState() {
  try {
    const value = JSON.parse(readStoredString(RESUME_KEY));
    return value && typeof value === "object" ? value : null;
  } catch {
    return null;
  }
}

export function readStoredString(key) {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writeStorage(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // Playback remains functional in browsers that disable storage.
  }
}

export function removeStorage(key) {
  try {
    localStorage.removeItem(key);
  } catch {
    // Stale preferences are harmless in browsers that disable storage.
  }
}
