// Checks web/live_model.js against operations and results written by
// live_model.go (TestLiveModelMatchesJS runs this with node).
'use strict';
const fs = require('fs');
const LM = require('../web/live_model.js');
const v = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
let fails = 0;
function fail(msg) { if (fails++ < 10) console.error(msg); }
function shape(m) {
  return LM.blocks(m).map(b => b.id + LM.canon(b.at) + b.chars.map(c => c.ch + LM.canon(c.m)).join('')).join('\n');
}
v.cases.forEach((tc, ci) => {
  let m = LM.load(tc.start);
  tc.steps.forEach((st, si) => {
    const changed = LM.apply(m, st.op);
    if (changed !== st.changed) fail(`case ${ci} step ${si}: changed ${changed}, want ${st.changed}: ${JSON.stringify(st.op)}`);
    if (LM.hash(m) !== st.hash) fail(`case ${ci} step ${si}: hash ${LM.hash(m)}, want ${st.hash}`);
    if (st.shape !== undefined && shape(m) !== st.shape) fail(`case ${ci} step ${si}: blocks\n${shape(m)}\nwant\n${st.shape}`);
    (st.spans || []).forEach(sp => {
      const got = LM.span(m, sp.a, sp.b);
      if ((got !== null) !== sp.ok || got && got.text !== sp.text) fail(`case ${ci} step ${si}: span ${sp.a}..${sp.b}: ${JSON.stringify(got)}, want ${JSON.stringify(sp)}`);
      // its first and last character are visible, and hold the same text
      if (got && (got.first === null) !== (got.text === '')) fail(`case ${ci} step ${si}: span ${sp.a}..${sp.b}: first ${got.first}, text ${JSON.stringify(got.text)}`);
      const again = got && got.first !== null && LM.span(m, got.first, got.last);
      if (again && again.text !== got.text) fail(`case ${ci} step ${si}: span ${sp.a}..${sp.b} from ${got.first} to ${got.last}: ${JSON.stringify(again.text)}`);
    });
    if (si % 7 === 0) m = LM.load(JSON.parse(JSON.stringify(LM.state(m)))); // state round trip
    if (si % 5 === 0) m = LM.clone(m);
  });
});
v.eff.forEach(e => {
  const got = LM.canon(LM.effAttrs(e.raw, e.text, e.prev));
  if (got !== e.want) fail(`effAttrs ${JSON.stringify(e)}: ${got}`);
});
(v.hrefs || []).forEach(e => {
  if (LM.okHref(e.h) !== e.ok) fail(`href ${JSON.stringify(e.h)}: ${!e.ok} in JS, ${e.ok} in Go`);
});
// one format joining 80000 runs: joined in one pass, not each onto all the
// text before it (review round 7: a rewrite clearing a mark)
{
  const m = LM.create(), items = [];
  for (let i = 0; i < 40000; i++) items.push({ t: 'a', m: { code: true } }, { t: 'b' });
  LM.apply(m, { op: 'ins', id: 'zzzzzzzzzz.0', after: '0.0', items: items });
  const t0 = Date.now();
  LM.apply(m, { op: 'fmt', spans: [['zzzzzzzzzz', 0, 80000]], mark: 'code' });
  const ms = Date.now() - t0, b = LM.blocks(m)[0];
  if (ms > 500 || b.chars.length !== 80000 || b.chars.some(c => c.m)) fail(`a format joining 80000 runs: ${ms} ms`);
}
if (fails) { console.error(fails + ' failures'); process.exit(1); }
console.log('ok', v.cases.length, 'cases');
