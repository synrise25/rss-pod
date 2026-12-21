const { test } = require('node:test');
const assert = require('node:assert/strict');
const { translations: { en: copy } } = require('../locale.js');
const { demoPayload, fetchPlayerData, initialSelection, playableEpisodes } = require('../episodes.js');

function episode(fields) {
  return playableEpisodes([{ id: 'episode', audio_url: '/episode.mp3', ...fields }], copy)[0];
}

test('cross-midnight publication keeps its edition day', () => {
  assert.equal(episode({ edition_date: '2026-09-26', published_at: '2026-09-27T01:00:00+08:00' }).dayKey, '2026-09-26');
});

test('episodes without an edition day do not fall back to publication time', () => {
  assert.equal(episode({ published_at: '2026-09-27T01:00:00+08:00' }).dayKey, '');
});

test('demo episodes explicitly provide their edition days', () => {
  const { dateOptions: [today, yesterday, dayBefore], episodes } = demoPayload(copy);
  assert.deepEqual(playableEpisodes(episodes, copy).map(episode => episode.dayKey), [
    today.key, today.key, today.key, today.key, today.key, today.key, yesterday.key, dayBefore.key,
  ]);
});

test('calendar and query boundaries use project timezone', async () => {
  const requests = [];
  const { dateOptions } = await fetchPlayerData(copy, {
    now: new Date('2026-09-26T17:00:00Z'),
    request: async url => {
      requests.push(url);
      return { ok: true, json: async () => url.endsWith('/sources')
        ? { sources: [], timezone: 'Asia/Shanghai' } : { episodes: [] } };
    },
  });
  assert.deepEqual(dateOptions.map(d => d.key), ['2026-09-27', '2026-09-26', '2026-09-25', '2026-09-24']);
  assert.equal(dateOptions[3].relativeLabel, '3 days ago');
  const params = new URL(requests[1], 'https://example.com').searchParams;
  assert.equal(params.get('since'), '2026-09-24');
  assert.equal(params.get('before'), '2026-09-28');
});

test('resume stays within the latest playable edition, even when today is empty', () => {
  const days = ['2026-09-27', '2026-09-26', '2026-09-25'].map(key => ({ key }));
  const episodes = playableEpisodes([
    { id: 'old', audio_url: '/old', edition_date: days[2].key },
    { id: 'unavailable', edition_date: days[0].key },
    { id: 'outside', audio_url: '/future', edition_date: '2026-09-28' },
    { id: 'latest', audio_url: '/latest', edition_date: days[1].key, published_at: '2026-09-27T01:00:00Z' },
    { id: 'saved', audio_url: '/saved', edition_date: days[1].key, published_at: '2026-09-26T23:00:00Z' },
  ], copy);
  const select = episodeID => initialSelection(episodes, days, { episodeID, currentTime: 45 });
  assert.equal(select('old').episode.id, 'latest');
  assert.equal(select('old').resumeAt, 0);
  assert.equal(select('saved').episode.id, 'saved');
  assert.equal(select('saved').resumeAt, 45);
  assert.equal(initialSelection([], days, null), null);
});
