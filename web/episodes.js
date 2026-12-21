// Keep edition days separate from publication timestamps. The server's
// timezone determines the calendar and both boundaries of the query.
export async function fetchPlayerData(copy, { session, request = fetch, now = new Date() } = {}) {
  const headers = { Accept: "application/json" };
  const sourcesResponse = await request("/api/v1/player/sources", { headers, signal: session?.signal });
  if (!sourcesResponse.ok) throw new Error(`player API returned ${sourcesResponse.status}`);
  const { sources, timezone } = await sourcesResponse.json();
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: timezone || "UTC", year: "numeric", month: "2-digit", day: "2-digit",
  }).formatToParts(now);
  const part = (name) => Number(parts.find((value) => value.type === name).value);
  const dateOptions = createDateOptions(copy, new Date(part("year"), part("month") - 1, part("day")));
  const params = new URLSearchParams({
    since: dateOptions[dateOptions.length - 1].key,
    before: dateKey(addDays(dateOptions[0].date, 1)),
    limit: "500",
  });
  const response = session
    ? await session.request(`/api/v1/admin/episodes?${params}`, { headers })
    : await request(`/api/v1/player/episodes?${params}`, { headers });
  if (!response.ok) throw new Error(`player API returned ${response.status}`);
  const { episodes } = await response.json();
  return {
    dateOptions,
    sources: Array.isArray(sources) ? sources : [],
    episodes: Array.isArray(episodes) ? episodes : [],
  };
}

export function playableEpisodes(episodes, copy) {
  return episodes
    .map((episode) => normalizeEpisode(episode, copy))
    .filter((episode) => episode.id && episode.audioURL)
    .sort((a, b) => b.dayKey.localeCompare(a.dayKey) || b.sortTime - a.sortTime);
}

export function initialSelection(episodes, dateOptions, resume) {
  const available = new Set(dateOptions.map((option) => option.key));
  const latest = episodes.find((episode) => available.has(episode.dayKey));
  if (!latest) return null;
  const saved = resume && episodes.find((episode) => episode.id === resume.episodeID);
  if (saved?.dayKey === latest.dayKey) return { episode: saved, resumeAt: resume.currentTime || 0 };
  return { episode: latest, resumeAt: 0 };
}

function normalizeEpisode(episode, copy) {
  const durationSeconds = Number(episode.audio_duration_seconds);
  return {
    id: String(episode.id || ""),
    hidden: episode.hidden === true,
    sourceID: String(episode.source_id || ""),
    title: String(episode.title || copy.untitled),
    audioURL: String(episode.audio_url || ""),
    durationSeconds: Number.isFinite(durationSeconds) && durationSeconds > 0 ? durationSeconds : null,
    dayKey: episode.edition_date || "",
    sortTime: Date.parse(episode.published_at) || 0,
  };
}

export function createDateOptions(copy, now = new Date()) {
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const formatter = new Intl.DateTimeFormat(copy.dateLocale, { month: "short", day: "numeric" });
  return copy.relativeDates.map((relativeLabel, index) => {
    const date = addDays(today, -index);
    return {
      relativeLabel,
      compactLabel: copy.compactRelativeDates?.[index] || relativeLabel,
      date,
      key: dateKey(date),
      monthDay: formatter.format(date),
    };
  });
}

function dateKey(date) {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

function addDays(date, days) {
  const next = new Date(date);
  next.setDate(next.getDate() + days);
  return next;
}

const demoTranslations = {
  en: {
    sources: ["Daily Brief", "Tech Radar", "Deep Reads"],
    titles: [
      "Why important thoughts surface at bedtime",
      "Open-source projects worth watching — Issue 182",
      "What would you do with more time?",
      "Can waking up early change your life?",
      "How engineers choose the right technology",
      "Which jobs will AI replace—and create?",
      "Five ideas worth revisiting",
      "How a small team maintains a large project",
    ],
  },
  "zh-CN": {
    sources: ["知乎日报", "V2EX 热门", "知乎话题"],
    titles: [
      "为什么我们总在睡前想起重要的事？关于记忆与焦虑的科学解释",
      "本周值得关注的开源项目 第 182 期",
      "如果给你一笔时间，你会用来做什么？来自 238 个真实回答的启发",
      "早起真的能改变人生吗？一项长达 5 年的追踪研究",
      "程序员如何优雅地进行技术选型？来自一线团队的实践经验",
      "AI 会取代哪些工作，又会创造哪些新机会？",
      "昨天最值得认真读完的五个回答",
      "一个小团队如何维护大型开源项目",
    ],
  },
};

export function demoPayload(copy) {
  const demoContent = demoTranslations[copy.lang];
  const dateOptions = createDateOptions(copy);
  const [today, yesterday, dayBefore] = dateOptions;
  const at = (option, hour, minute) => {
    const date = new Date(option.date);
    date.setHours(hour, minute, 0, 0);
    return date.toISOString();
  };
  return {
    dateOptions,
    sources: [
      { id: "zhihu-daily", name: demoContent.sources[0] },
      { id: "v2ex-hot", name: demoContent.sources[1] },
      { id: "zhihu-topic", name: demoContent.sources[2] },
    ],
    episodes: [
      demoEpisode("demo-1", "zhihu-daily", demoContent.titles[0], today.key, at(today, 7, 30)),
      demoEpisode("demo-2", "v2ex-hot", demoContent.titles[1], today.key, at(today, 6, 45)),
      demoEpisode("demo-3", "zhihu-topic", demoContent.titles[2], today.key, at(today, 5, 40)),
      demoEpisode("demo-4", "zhihu-daily", demoContent.titles[3], today.key, at(today, 5, 10)),
      demoEpisode("demo-5", "v2ex-hot", demoContent.titles[4], today.key, at(today, 4, 20)),
      demoEpisode("demo-6", "zhihu-topic", demoContent.titles[5], today.key, null, at(today, 3, 55)),
      demoEpisode("demo-7", "zhihu-daily", demoContent.titles[6], yesterday.key, at(yesterday, 20, 15)),
      demoEpisode("demo-8", "v2ex-hot", demoContent.titles[7], dayBefore.key, at(dayBefore, 18, 20)),
    ],
  };
}

function demoEpisode(id, sourceID, title, editionDate, originalPublishedAt, publishedAt = originalPublishedAt) {
  return {
    id,
    source_id: sourceID,
    title,
    audio_url: "/demo.mp3",
    audio_duration_seconds: 30,
    edition_date: editionDate,
    published_at: publishedAt,
    original_published_at: originalPublishedAt,
  };
}
