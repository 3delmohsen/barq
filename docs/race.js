// Plays back two measured downloads of the same 100 MB file. The times are the
// result of "go run ./cmd/bench -rate 5", they are not made up here.
const race = document.querySelector('.race');
const lanes = [...race.querySelectorAll('.lane')].map((lane) => {
  const bar = lane.querySelector('.bar'), time = lane.querySelector('.num'), whole = +lane.dataset.seconds;
  const parts = Array.from({ length: +lane.dataset.parts }, (_, i) => {
    const part = document.createElement('i'), fill = document.createElement('b');
    part.append(fill);
    bar.append(part);
    // The connections do not all finish at the same moment.
    return { fill, need: lane.dataset.parts === '1' ? 1 : .62 + ((i * 7) % 11) / 28 };
  });
  return (t) => {
    const at = Math.min(t / whole, 1);
    parts.forEach((p) => { p.fill.style.width = Math.min(at / p.need, 1) * 100 + '%'; });
    time.textContent = Math.min(t, whole).toFixed(1) + ' ' + race.dataset.unit;
  };
});
const longest = Math.max(...[...race.querySelectorAll('.lane')].map((l) => +l.dataset.seconds));
let run = 0;
function start() {
  const mine = ++run, from = performance.now();
  requestAnimationFrame(function step(now) {
    if (mine !== run) return;
    const t = Math.max(0, now - from) / 1000;
    lanes.forEach((show) => show(t));
    if (t < longest) requestAnimationFrame(step);
  });
}
race.querySelector('.again').onclick = start;
if (matchMedia('(prefers-reduced-motion: reduce)').matches) lanes.forEach((show) => show(longest));
else {
  lanes.forEach((show) => show(0));
  new IntersectionObserver((seen, watch) => { if (seen[0].isIntersecting) { watch.disconnect(); start(); } }, { threshold: .5 }).observe(race);
}
