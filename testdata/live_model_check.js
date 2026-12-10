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
if (fails) { console.error(fails + ' failures'); process.exit(1); }
console.log('ok', v.cases.length, 'cases');
