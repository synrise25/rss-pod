const { test } = require('node:test');
const assert = require('node:assert/strict');
const { createEpisodeList } = require('../player-view.js');
const { Playback } = require('../playback.js');
const { translations: { en: copy } } = require('../locale.js');

function fixture() {
  class Element {
    constructor() {
      this.classes = new Set();
      this.attributes = {};
      this.dataset = {};
      this.children = [];
      this.scrollTop = 0;
      this.classList = {
        toggle: (name, enabled) => enabled ? this.classes.add(name) : this.classes.delete(name),
        contains: name => this.classes.has(name),
      };
    }
    setAttribute(name, value) { this.attributes[name] = value; }
    removeAttribute(name) { delete this.attributes[name]; }
    addEventListener() {}
    append(child) { this.children.push(...(child.fragment ? child.children : [child])); }
    replaceChildren(child) { this.children = []; this.append(child); }
  }
  const episodeList = new Element();
  const audio = new EventTarget();
  audio.paused = true;
  const playToggle = new Element();
  const rowTemplate = {
    content: {
      firstElementChild: {
        cloneNode() {
          const row = new Element();
          const parts = Object.fromEntries(['.episode-play-button', '.episode-source', '.episode-title', '.episode-time']
            .map(selector => [selector, new Element()]));
          row.querySelector = selector => parts[selector] || null;
          return row;
        },
      },
    },
  };
  const episodes = ['a', 'b'].map(id => ({ id, title: `Episode ${id}`, sourceID: 'source' }));
  episodeList.ownerDocument = { createDocumentFragment: () => Object.assign(new Element(), { fragment: true }) };
  const elements = { audio, playToggle, episodeList, rowTemplate, previousButton: {}, nextButton: {} };
  audio.load = () => {};
  const player = new Playback(audio, { browser: {}, onPlayingChange: () => list.updatePlayback() });
  const list = createEpisodeList(elements, player, copy, () => 'Source');
  player.setQueue(episodes);
  player.selectEpisode(episodes[0]);
  list.render();
  return { player, list, audio, playToggle, episodeList };
}

function assertControls(f, currentID, playing) {
  assert.equal(f.playToggle.classList.contains('is-playing'), playing);
  assert.equal(f.playToggle.attributes['aria-label'], playing ? 'Pause' : 'Play');
  for (const row of f.episodeList.children) {
    const active = playing && row.dataset.episodeId === currentID;
    const label = `${active ? 'Pause' : 'Play'}: Episode ${row.dataset.episodeId}`;
    assert.equal(row.classList.contains('is-playing'), active);
    assert.equal(row.attributes['aria-label'], label);
    assert.equal(row.querySelector('.episode-play-button').attributes['aria-label'], label);
  }
}

test('play and pause events keep both controls synchronized through repeated toggles', () => {
  const f = fixture();
  const row = f.episodeList.children[0];
  for (const playing of [false, true, false, true, false]) {
    f.audio.paused = !playing;
    f.audio.dispatchEvent(new Event(playing ? 'play' : 'pause'));
    assertControls(f, 'a', playing);
    assert.equal(f.episodeList.children[0], row, 'keep the focused row mounted');
  }
});

test('switching episodes moves the pause symbol to the active row and survives list rerenders', () => {
  const f = fixture();
  f.audio.paused = false;
  f.audio.dispatchEvent(new Event('play'));
  f.player.selectEpisode(f.player.queue[1]);
  f.list.updatePlayback();
  assertControls(f, 'b', true);
  f.list.render();
  assertControls(f, 'b', true);
  f.audio.paused = true;
  f.audio.dispatchEvent(new Event('pause'));
  assertControls(f, 'b', false);
});
