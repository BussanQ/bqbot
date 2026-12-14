import { cp, mkdir, readdir, rm } from "node:fs/promises";

const source = new URL("../web/", import.meta.url);
const target = new URL("./www/", import.meta.url);
await rm(target, { recursive: true, force: true });
await mkdir(target);
for (const entry of await readdir(source)) {
  if (entry === "vendor" || entry === "welcome.png" || /\.(html|css|js)$/.test(entry)) {
    await cp(new URL(entry, source), new URL(entry, target), { recursive: true });
  }
}

// The offline QR decoder is only used by the native camera screens.
for (const [file, destination] of [["dist/jsQR.js", "jsQR.js"], ["LICENSE", "jsQR-LICENSE.txt"]]) {
  await cp(new URL("./node_modules/jsqr/" + file, import.meta.url), new URL("vendor/" + destination, target));
}
