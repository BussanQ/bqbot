// Rebuild the offline WebView dependency with npm ci && npm run build in this directory.
import { build } from "esbuild";
import { readFile, readdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dir = path.dirname(fileURLToPath(import.meta.url));
const dest = path.resolve(dir, "../../web/vendor");
const bundle = await build({
  absWorkingDir: dir,
  stdin: {
    contents: 'export {default as MarkdownIt} from "markdown-it"; export {default as katex} from "katex"; export {parseFragment} from "parse5";',
    resolveDir: dir,
  },
  bundle: true, format: "esm", platform: "browser", target: "es2020", minify: true, metafile: true,
  legalComments: "inline", outfile: path.join(dest, "chat-format.js"),
  banner: {js: "/* Bundled by scripts/chat-format/build.mjs. See chat-format-LICENSES.txt. */"},
});
const packages = new Set();
for (const file of Object.keys(bundle.metafile.inputs)) {
  const match = file.match(/^(.*node_modules\/(?:@[^/]+\/)?[^/]+)\//);
  if (match) packages.add(match[1]);
}
const notices = [];
for (const pkg of [...packages].sort()) {
  const root = path.join(dir, pkg);
  const {name, version} = JSON.parse(await readFile(path.join(root, "package.json"), "utf8"));
  const licenses = (await readdir(root)).filter(n => /^(license|licence|copying)([-.]|$)/i.test(n));
  if (!licenses.length) throw new Error("Missing license file for " + name);
  const texts = await Promise.all(licenses.map(n => readFile(path.join(root, n), "utf8")));
  notices.push([name + " " + version, ...texts].join("\n"));
}
await writeFile(path.join(dest, "chat-format-LICENSES.txt"), notices.join("\n\n"));
