// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

// The README's demo: drives the frontend in headless Chrome (cdp.mjs),
// served by the server-mode build against origin-fake with a survey sky,
// and writes a PNG per GIF frame to OUT. scripts/demo.sh runs it.
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { launch } from "./cdp.mjs";

const { APP, FAKE, OUT } = process.env;
mkdirSync(OUT, { recursive: true });
const p = await launch(`http://${APP}/`);
const q = (s) => `document.querySelector(${JSON.stringify(s)})`;
const click = (s) => p.js(`${q(s)}.click()`);
let n = 0;
// shot writes the page as hold frames (a longer pause in the GIF).
const shot = async (hold = 1) => {
  const r = await p.send("Page.captureScreenshot", { format: "png" });
  for (let i = 0; i < hold; i++) writeFileSync(join(OUT, `f${String(n++).padStart(3, "0")}.png`), Buffer.from(r.data, "base64"));
};

try {
  await p.until(`${q("#activity")} && document.title === "Nightglass"`);
  await p.until(`${q("#quickstart-dialog")}.open`, 10000).catch(() => {});
  await p.js(`document.querySelectorAll("dialog[open]").forEach((d) => d.close())`);
  // A location (the e2e tests'), then connect.
  await click("#open-settings");
  await p.until(`${q("#settings-dialog")}.open`);
  await p.js(`(() => { const f = ${q("#settings-form")};
    f.LatDeg.value = "45.815"; f.LonDeg.value = "15.982"; f.TimeZone.value = "Europe/Zagreb";
    f.requestSubmit([...f.querySelectorAll("button")].find((b) => b.value === "save")); })()`);
  await p.until(`!${q("#settings-dialog")}.open`);
  await p.js(`${q("#connect-dialog")}.open || ${q("#open-connect")}.click()`);
  await p.js(`${q("#host")}.value = ${JSON.stringify(FAKE)}`);
  await click("#connect");
  await p.until(`${q("#conn")}.textContent.startsWith("Connected to")`, 15000);
  await p.until(`${q("#st-task")}.textContent === "Ready To Image"`, 15000);
  await p.js(`document.querySelectorAll("dialog[open]").forEach((d) => d.close())`);

  // The Planetarium, M 31 chosen and centred there.
  await click(".tab[data-pane='mp-planetarium']");
  await p.until(`${q("#sky-empty")}.hidden && ${q("#sky")}.width > 0`, 10000);
  await sleep(1500);
  await shot(3);
  await click(".tab[data-pane='mp-targets']");
  await sleep(800);
  await p.js(`[...document.querySelectorAll("#rows .trow")].find((r) => r.textContent.includes("Andromeda Galaxy")).click()`);
  await sleep(800);
  await shot(3);
  await p.until(`!${q("#center-target")}.disabled`);
  await click("#center-target");
  await sleep(1500);
  await shot(3);
  // Go to: the live view while the mount slews, then the survey's field
  // (up to CDS's timeout and the mirror's tiles when CDS is down).
  await click(".tab[data-pane='mp-liveview']");
  await p.until(`!${q("#goto")}.disabled`);
  await click("#goto");
  for (let i = 0; i < 4; i++) { await sleep(1500); await shot(); }
  await sleep(Number(process.env.TILE_WAIT ?? 50) * 1000);
  await shot(2);
  // Image: the stack deepens.
  await p.until(`!${q("#image")}.disabled`, 30000);
  await click("#image");
  for (let i = 0; i < 6; i++) { await sleep(2500); await shot(); }
  // The Mount and Focuser panes.
  await click(".tab[data-pane='cp-mount']");
  await sleep(600);
  await shot(2);
  await click(".tab[data-pane='cp-focuser']");
  await sleep(600);
  await shot(2);
  // Finish: the saved image, then the Final Image tab.
  await p.until(`!${q("#finish-imaging")}.disabled`, 20000);
  await click("#finish-imaging");
  await p.until(`${q("#view-dialog")}.open`, 20000);
  await sleep(1500);
  await shot(3);
  await p.js(`${q("#view-dialog")}.close()`);
  await click(".tab[data-pane='mp-gallery']");
  await sleep(2000);
  await shot(3);
} finally {
  await p.close();
}
console.log(`${n} frames`);
