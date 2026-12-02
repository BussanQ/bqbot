import { cp, mkdir, readdir, rm } from "node:fs/promises";

const source = new URL("../web/", import.meta.url);
const target = new URL("./www/", import.meta.url);
await rm(target, { recursive: true, force: true });
await mkdir(target);
for (const entry of await readdir(source)) {
  if (entry === "vendor" || /\.(html|css|js)$/.test(entry)) {
    await cp(new URL(entry, source), new URL(entry, target), { recursive: true });
  }
}
