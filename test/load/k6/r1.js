// R1 (T12b): the messaging service on its own, driven open-loop.
//
// One k6 run is one phase: a ramp of steps, each a constant-arrival-rate
// scenario (the generator starts requests on a schedule whatever the service
// answers, so a slow answer cannot slow the offered load down: there is no
// coordinated omission). A request that finds no free virtual user is counted as
// dropped, which means the generator, not the service, was the limit.
//
// Environment (all strings):
//   BASE        the service, e.g. http://sms-service:8090
//   TOKEN       its bearer token
//   STEPS       comma-separated rates in requests per second, e.g. 100,200,500
//   STEP_SECONDS  how long each step lasts
//   GAP_SECONDS idle time between steps, so one step's tail does not land in the next
//   REPLAY_PCT  0-100: share of requests that repeat a key of the earlier phase
//   POOL_STEPS, POOL_COUNTS  the steps of the earlier (unique) phase and how many keys each
//               stored; replays draw from those keys. The key of index n is "k-<n>" and
//               its request is body(n), both fixed, so a repeat is byte-identical to
//               the first send. The earlier phase must have been run with the same
//               STEP_SECONDS (its offsets are derived from them)
//   NEW_BASE    first index of this phase's own new keys (the recipient numbers stay disjoint)
//   PHASE       a label for the new keys of this phase
//   POOL_CAMPAIGN the campaign tag the earlier phase's messages carry: a repeat must be the same request, tags included
//   MAX_VUS     the most virtual users one step may use
//   CAMPAIGN_ID the tags.campaign_id of every message (the provider's stats can then be asked per run)
import http from 'k6/http';
import exec from 'k6/execution';
import { Counter, Trend } from 'k6/metrics';

const BASE = __ENV.BASE;
const TOKEN = __ENV.TOKEN;
const STEPS = __ENV.STEPS.split(',').map(Number);
const SECS = Number(__ENV.STEP_SECONDS || 30);
const GAP = Number(__ENV.GAP_SECONDS || 3);
const REPLAY_PCT = Number(__ENV.REPLAY_PCT || 0);
const POOL_STEPS = (__ENV.POOL_STEPS || '').split(',').filter((x) => x).map(Number);
const POOL_COUNTS = (__ENV.POOL_COUNTS || '').split(',').filter((x) => x).map(Number);
const NEW_BASE = Number(__ENV.NEW_BASE || 0);
const PHASE = __ENV.PHASE || 'p';
const CAMPAIGN = __ENV.CAMPAIGN_ID || '';
const POOL_CAMPAIGN = __ENV.POOL_CAMPAIGN || CAMPAIGN;
const MAX_VUS = Number(__ENV.MAX_VUS || 1200);
const URL = BASE + '/v1/messages';

// Offsets into the key space: step i starts after the keys of step i-1, with a
// margin (the arrival-rate executor starts one more iteration than rate x
// duration, and two steps must never share a key).
function offsetsOf(steps, secs) {
  const out = [];
  let at = 0;
  for (const r of steps) {
    out.push(at);
    at += Math.ceil(r * secs * 1.05) + 20;
  }
  return out;
}
const OFFSETS = offsetsOf(STEPS, SECS);
const POOL_OFFSETS = offsetsOf(POOL_STEPS, SECS);
const POOL = POOL_COUNTS.reduce((a, b) => a + b, 0);

// keyIndex maps a position h in [0, POOL) to the index of a key the earlier
// phase really stored.
function keyIndex(h) {
  let left = h;
  for (let j = 0; j < POOL_COUNTS.length; j++) {
    if (left < POOL_COUNTS[j]) return POOL_OFFSETS[j] + left;
    left -= POOL_COUNTS[j];
  }
  return POOL_OFFSETS[0];
}

const M = {};
for (const r of STEPS) {
  M[r] = {
    started: new Counter('started_' + r),
    ok: new Counter('ok_' + r), // 2xx without the replay header
    replayed: new Counter('replayed_' + r), // 2xx with it
    replayMissed: new Counter('replay_missed_' + r), // a "repeat" that was stored as new: its key was not there
    limited: new Counter('http429_' + r),
    unavailable: new Counter('http5xx_' + r),
    other: new Counter('other_' + r),
    failed: new Counter('failed_' + r), // no HTTP answer at all (refused, reset, timeout)
    first: new Trend('lat_first_' + r, true),
    replay: new Trend('lat_replay_' + r, true),
    all: new Trend('lat_all_' + r, true),
    ts: new Trend('ts_' + r),
  };
}

export const options = {
  discardResponseBodies: true,
  summaryTrendStats: ['min', 'med', 'p(90)', 'p(95)', 'p(99)', 'p(99.9)', 'max', 'avg', 'count'],
  scenarios: Object.fromEntries(
    STEPS.map((r, i) => [
      's' + r,
      {
        executor: 'constant-arrival-rate',
        rate: r,
        timeUnit: '1s',
        duration: SECS + 's',
        startTime: i * (SECS + GAP) + 's',
        // Concurrency needed is rate x latency; a generous pool, so that running
        // out of it means the service answered slowly, which "dropped" shows.
        preAllocatedVUs: Math.min(Math.ceil(r / 4) + 20, 400, MAX_VUS),
        maxVUs: Math.min(Math.ceil(r * 0.8) + 100, MAX_VUS),
        exec: 'step',
        env: { STEP: String(r), OFFSET: String(OFFSETS[i]) },
        gracefulStop: '15s',
      },
    ]),
  ),
  thresholds: Object.fromEntries(STEPS.map((r) => ['dropped_iterations{scenario:s' + r + '}', ['count>=0']])),
};

function phone(n) {
  return '+90555' + String(n).padStart(7, '0');
}

function bodyOf(n, campaign) {
  return JSON.stringify({
    to: phone(n),
    body: 'R1 load test message ' + n,
    tags: { campaign_id: campaign },
  });
}

const HEADERS = { 'Content-Type': 'application/json', Authorization: 'Bearer ' + TOKEN };

export function step() {
  const r = __ENV.STEP;
  const m = M[r];
  const i = exec.scenario.iterationInTest;
  const off = Number(__ENV.OFFSET);
  m.started.add(1);
  m.ts.add(Date.now());

  let key;
  let body;
  let isRepeat = false;
  if (REPLAY_PCT > 0 && i % 100 < REPLAY_PCT && POOL > 0) {
    // A key from the earlier phase, picked by a fixed multiplicative step so
    // that every run repeats the same keys and no key is hit by two requests
    // of one step at the same moment.
    const n = keyIndex(((off + i) * 7919 + 13) % POOL);
    key = 'k-' + n;
    body = bodyOf(n, POOL_CAMPAIGN);
    isRepeat = true;
  } else if (POOL === 0) {
    // The unique phase: its keys are the pool the later phases repeat.
    key = 'k-' + (off + i);
    body = bodyOf(off + i, CAMPAIGN);
  } else {
    const n = NEW_BASE + off + i;
    key = 'm-' + PHASE + '-' + n;
    body = bodyOf(n, CAMPAIGN);
  }

  const res = http.post(URL, body, {
    headers: Object.assign({ 'Idempotency-Key': key }, HEADERS),
    timeout: '10s',
    tags: { step: r, kind: isRepeat ? 'repeat' : 'new' },
  });
  const ms = res.timings.duration;
  m.all.add(ms);
  if (res.status === 0) {
    m.failed.add(1);
  } else if (res.status === 202) {
    if (res.headers['Idempotent-Replayed'] === 'true') {
      m.replayed.add(1);
      m.replay.add(ms);
    } else {
      m.ok.add(1);
      m.first.add(ms);
      if (isRepeat) m.replayMissed.add(1);
    }
  } else if (res.status === 429) {
    m.limited.add(1);
  } else if (res.status >= 500) {
    m.unavailable.add(1);
  } else {
    m.other.add(1);
  }
}

export function handleSummary(data) {
  const out = { steps: {}, seconds: SECS, offsets: OFFSETS };
  const v = (name, key) => {
    const x = data.metrics[name];
    return x && x.values && x.values[key] !== undefined ? x.values[key] : 0;
  };
  for (const r of STEPS) {
    const t = (name) => ({
      count: v(name, 'count'), min: v(name, 'min'), p50: v(name, 'med'), p90: v(name, 'p(90)'), p95: v(name, 'p(95)'),
      p99: v(name, 'p(99)'), p999: v(name, 'p(99.9)'), max: v(name, 'max'), avg: v(name, 'avg'),
    });
    out.steps[r] = {
      rate: r,
      started: v('started_' + r, 'count'),
      ok: v('ok_' + r, 'count'),
      replayed: v('replayed_' + r, 'count'),
      replay_missed: v('replay_missed_' + r, 'count'),
      http429: v('http429_' + r, 'count'),
      http5xx: v('http5xx_' + r, 'count'),
      other: v('other_' + r, 'count'),
      failed: v('failed_' + r, 'count'),
      dropped: v('dropped_iterations{scenario:s' + r + '}', 'count'),
      first_ms: t('lat_first_' + r),
      replay_ms: t('lat_replay_' + r),
      all_ms: t('lat_all_' + r),
      first_start_ms: v('ts_' + r, 'min'),
      last_start_ms: v('ts_' + r, 'max'),
    };
  }
  // k6 prints its banner and the last progress lines to stdout too; the markers say where the summary is.
  return { stdout: '\n@@R1-SUMMARY@@\n' + JSON.stringify(out, null, 1) + '\n@@END@@\n' };
}
