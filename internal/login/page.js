// SPDX-License-Identifier: Apache-2.0
// Moves the camera of the paper sea with the pointer. It reads nothing else.
(() => {
  const world = document.getElementById("world"), still = matchMedia("(prefers-reduced-motion: reduce)");
  const aim = [0, 0], at = [0, 0];
  let last = 0;
  const move = now => {
    const ease = 1 - Math.exp(-Math.min(now - last, 50) / 140);
    last = now;
    for (const i of [0, 1]) at[i] += (aim[i] - at[i]) * ease;
    const moving = Math.hypot(aim[0] - at[0], aim[1] - at[1]) > .0005;
    if (!moving) at.splice(0, 2, ...aim);
    world.style.transform = `translate(calc(${-8 * at[0]} * var(--u)), calc(${-3 * at[1]} * var(--u))) rotateX(${1.2 * at[1]}deg) rotateY(${-2.4 * at[0]}deg)`;
    if (moving) requestAnimationFrame(move); else last = 0;
  };
  const look = (x, y) => {
    if (still.matches) x = y = 0;
    aim[0] = x; aim[1] = y;
    if (!last) { last = performance.now(); requestAnimationFrame(move); }
  };
  addEventListener("pointermove", e => look(e.clientX / innerWidth * 2 - 1, e.clientY / innerHeight * 2 - 1), { passive: true });
  document.documentElement.addEventListener("pointerleave", () => look(0, 0));
  still.addEventListener("change", () => look(0, 0));
})();
