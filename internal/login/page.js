// SPDX-License-Identifier: Apache-2.0
// Plays a rough sea as a stop-motion loop of paper pieces: at full speed while
// the pointer moves, almost stopped while it rests. A piece is only put down,
// moved, swapped for the next drawing or hidden behind another, never bent. It
// reads nothing else on the page.
(() => {
  const poses = 96, perSecond = 12, idle = .03, turn = 2 * Math.PI;
  const world = document.getElementById("world"), still = matchMedia("(prefers-reduced-motion: reduce)");
  const art = Object.fromEntries([...world.children].map(img => [img.id, img]));

  // The rows of the sea, from the horizon to the viewer: place and depth, the
  // drawings of its water, and its waves as [drawings, first pose, place]. Far
  // waves are small and quick, near ones big and slow. Lengths are in --u.
  const rows = [
    { y: 7, z: -115, water: ["far1"], size: 20, life: 30, waves: [["break", 0, -50], ["twin", 14, 6], ["break", 30, -22], ["twin", 46, -60], ["break", 58, 14], ["twin", 74, -14]] },
    { y: 11, z: -80, water: ["far2", "far3"], size: 34, life: 38, waves: [["twin", 6, -34], ["break", 26, 0], ["twin", 50, -62], ["break", 66, -18], ["twin", 84, 14]] },
    { y: 17, z: -48, water: ["near1", "near2", "near3"], size: 52, life: 48, waves: [["break", 88, -12], ["twin", 20, -52], ["twin", 44, 2], ["break", 66, -58]] },
    { y: 25, z: -16, water: ["near1", "near2", "near3"], size: 58, life: 52, waves: [["twin", 0, -58], ["break", 34, -36], ["twin", 64, -6]] },
    { y: 33, z: 16, water: ["near1", "near2", "near3"], size: 60, life: 56, waves: [["break", 12, -4], ["twin", 60, -50]] },
  ];
  // A wave builds slowly, breaks fast and leaves its foam behind: the share of
  // its life at which each of its drawings is put down, and how far it has come.
  const change = [0, .2, .38, .52, .62, .78], way = [0, .2, .42, .62, .79, .91, 1];
  // Where the crest is in each drawing, as a share of its width. Drawings are
  // put down by the crest, so that a swap never throws a wave back.
  const crest = { break: [.55, .57, .64, .66, .62, .42], twin: [.67, .78, .77, .75, .65, .72], splash: [.55, .55, .5, .35] };
  const at = (list, x) => { const n = Math.min(Math.floor(x), list.length - 2); return list[n] + (list[n + 1] - list[n]) * (x - n); };

  const left = -79, wide = 140, over = 30, tall = 60, dots = 16; // of a row's canvas
  rows.forEach((row, i) => {
    const el = document.createElement("canvas");
    el.width = wide * dots; el.height = tall * dots;
    el.style.cssText = `--x:${left};--y:${row.y - over};--w:${wide};--z:${row.z}`;
    Object.assign(row, { i, el, ctx: el.getContext("2d") });
  });

  // The same small error at every pass, like a piece put back by hand.
  const slip = (pose, n) => { const x = Math.sin(pose * 127.1 + n * 311.7) * 43758.5; return (x - Math.floor(x)) * 2 - 1; };
  // Puts a drawing down with its crest at x and its lower edge at y.
  const put = (row, kind, n, x, y, scale, tilt) => {
    const img = art[kind + (n + 1)];
    row.ctx.setTransform(1, 0, 0, 1, (x - left) * dots, (y + over) * dots);
    row.ctx.rotate(tilt);
    row.ctx.scale(scale, scale);
    row.ctx.drawImage(img, -img.naturalWidth * crest[kind][n], -img.naturalHeight);
  };

  const draw = (row, pose) => {
    const { i, ctx, size, life } = row, scale = size * dots / 1090;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, wide * dots, tall * dots);
    row.waves.forEach(([kind, first, place], n) => {
      const age = ((pose - first + poses) % poses) / life;
      if (age >= 1) return;
      const drawing = change.findLastIndex(c => age >= c), x = place + size * .6 * at(way, age * 6);
      // Up from behind the water in front, and down behind it again.
      const under = 3 + size * (.13 + .3 * Math.max(0, 1 - age / .16, (age - .82) / .18));
      put(row, kind, drawing, x, under + .15 * slip(pose, n), scale, .08 * Math.min(age / .7, 1) - .04 + .004 * slip(pose, n + 5));
      // Water thrown up where the crest comes down: fast up, a rest, down.
      const thrown = (age - .5) / .3;
      if (thrown < 0 || thrown >= 1) return;
      const high = 4 * thrown * (1 - thrown);
      put(row, "splash", Math.floor(thrown * 4), x + size * (.2 + .1 * thrown), 2 + size * (.43 - .22 * high), scale * .8, .25 * thrown - .05);
    });
    // The water itself does not travel. It goes round: forward on top of a
    // swell and back in the trough.
    const swell = turn * (4 - (i > 1)) * pose / poses - i * 1.3, reach = .5 + .35 * i, img = art[row.water[Math.floor(pose / 4) % row.water.length]];
    ctx.setTransform(1, 0, 0, 1, (reach * Math.sin(swell) + .12 * slip(pose, i) - 78 - left) * dots, (over - reach * .7 * Math.cos(swell)) * dots);
    ctx.rotate(.006 * Math.sin(swell + 1));
    ctx.drawImage(img, 0, 0);
  };

  let pose = 40, time = pose, speed = idle, moved = -1e9, last = 0;
  const show = () => {
    const now = turn * pose / poses, x = Math.sin(now), y = Math.sin(2 * now + 1);
    world.style.transform = `translate(calc(${-3 * x} * var(--u)), calc(${-y} * var(--u))) rotateX(${.5 * y}deg) rotateY(${-x}deg)`;
    art.sun.style.rotate = `${.25 * slip(pose >> 1, 40)}deg`;
    for (const row of rows) draw(row, pose);
  };
  const play = now => {
    const past = Math.min(now - last, 100), on = now - moved < 150;
    last = now;
    speed += ((on ? 1 : idle) - speed) * (1 - Math.exp(-past / (on ? 90 : 450)));
    time = (time + past / 1000 * perSecond * speed) % poses;
    if (pose !== Math.floor(time)) { pose = Math.floor(time); show(); }
    if (!still.matches) requestAnimationFrame(play);
  };
  Promise.all(Object.values(art).map(img => img.decode())).then(() => {
    show();
    world.replaceChildren(art.sun, ...rows.map(row => row.el));
    addEventListener("pointermove", () => { moved = performance.now(); }, { passive: true });
    still.addEventListener("change", () => { if (!still.matches) requestAnimationFrame(play); });
    if (!still.matches) requestAnimationFrame(play);
  }, () => {}); // without a drawing the sheets stay as they lie
})();
