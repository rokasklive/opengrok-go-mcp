// SPDX-License-Identifier: Apache-2.0
// Plays the paper sea as a stop-motion loop: at full speed while the pointer
// moves, almost stopped while it rests. It reads nothing else on the page.
(() => {
  const poses = 48, perSecond = 12, idle = .03, turn = 2 * Math.PI, strip = 12;
  const world = document.getElementById("world"), still = matchMedia("(prefers-reduced-motion: reduce)");
  // The same small error at every pass, like a sheet put back by hand.
  const slip = (pose, n) => { const x = Math.sin(pose * 127.1 + n * 311.7) * 43758.5; return (x - Math.floor(x)) * 2 - 1; };

  const sheets = [...world.children].map((img, i) => {
    const sheet = { el: img, i };
    if (i) img.decode().then(() => { // all but the sun are water
      const w = img.naturalWidth, h = img.naturalHeight, room = Math.round(w * .09), el = document.createElement("canvas");
      el.width = w; el.height = h + room;
      el.style.cssText = img.style.cssText;
      el.style.setProperty("--y", img.style.getPropertyValue("--y") - room / w * img.style.getPropertyValue("--w"));
      Object.assign(sheet, { el, img, w, h, room, ctx: el.getContext("2d") });
      draw(sheet);
      img.replaceWith(el);
    }).catch(() => {}); // the drawing stays as it is
    return sheet;
  });

  // Heaves the drawing in upright strips, so that a crest rises and leans over.
  // Whole turns per loop, so that the end meets the start.
  const draw = ({ ctx, img, i, w, h, room }) => {
    if (!ctx) return;
    const now = turn * pose / poses, high = 22 + 13 * i, long = turn / (620 + 110 * i);
    const lift = x => high * (.72 * Math.sin(x * long + 2 * now + i * 2.1) + .34 * Math.sin(x * long * 2.3 + 3 * now + i));
    const lean = x => high * .8 * Math.cos(x * long + 2 * now + i * 2.1);
    // Whole pixels, so that strips meet without a gap or a seam. The two sides
    // of the sheet never lean inwards, where they would show.
    const edge = x => { const at = Math.round(x + lean(x)); return x <= 0 ? Math.min(at, 0) : x >= w ? Math.max(at, w) : at; };
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, w, h + room);
    for (let x = 0; x < w; x += strip) {
      const cut = Math.min(strip, w - x), left = edge(x), wide = edge(x + cut) - left;
      ctx.setTransform(wide / cut, (lift(x + cut) - lift(x)) / cut, 0, 1, left, room + lift(x));
      ctx.drawImage(img, x, 0, cut, h, 0, 0, cut, h);
    }
  };

  let pose = 0, time = 0, speed = idle, moved = -1e9, last = 0;
  const show = () => {
    const now = turn * pose / poses, x = Math.sin(now), y = Math.sin(2 * now + 1);
    world.style.transform = `translate(calc(${-5 * x} * var(--u)), calc(${-1.6 * y} * var(--u))) rotateX(${.7 * y}deg) rotateY(${-1.6 * x}deg)`;
    for (const sheet of sheets) {
      const { el, i } = sheet, roll = 2 * now + i * 1.9;
      el.style.translate = `calc(${i * .38 * Math.cos(roll) + .1 * slip(pose, i)} * var(--u)) calc(${i * .26 * Math.sin(roll) + .1 * slip(pose, i + 9)} * var(--u))`;
      el.style.rotate = `${i * .14 * Math.sin(roll + 1) + .12 * slip(pose, i + 20)}deg`;
      draw(sheet);
    }
  };
  const play = now => {
    const past = Math.min(now - last, 100), on = now - moved < 150;
    last = now;
    speed += ((on ? 1 : idle) - speed) * (1 - Math.exp(-past / (on ? 90 : 450)));
    time = (time + past / 1000 * perSecond * speed) % poses;
    if (pose !== Math.floor(time)) { pose = Math.floor(time); show(); }
    if (!still.matches) requestAnimationFrame(play);
  };
  addEventListener("pointermove", () => { moved = performance.now(); }, { passive: true });
  still.addEventListener("change", () => { if (!still.matches) requestAnimationFrame(play); });
  if (!still.matches) requestAnimationFrame(play);
})();
