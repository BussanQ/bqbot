// Rebuild the offline WebView dependency with npm ci && npm run build in this directory.
import { build } from "esbuild";
import { readFile, readdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const dir = path.dirname(fileURLToPath(import.meta.url));
const dest = path.resolve(dir, "../../web/vendor");

// Build the lookup tables once in Node. Unpacking strings with charCodeAt
// during module evaluation has coincided with iOS WebContent crashes.
function literal(value) {
  if (ArrayBuffer.isView(value)) return `new ${value.constructor.name}([${value.join(",")}])`;
  return JSON.stringify(value);
}

const formatTables = {
  name: "precompute-format-tables",
  setup(builder) {
    // Use markdown-it's own punctuation list for its ASCII escape table.
    builder.onLoad({filter: /[/\\]markdown-it[/\\]dist[/\\]markdown-it\.mjs$/}, async ({path: file}) => {
      const source = await readFile(file, "utf8");
      const init = /var ESCAPED = \[\];\s*for .+ESCAPED\.push\(0\);\s*(".+")\.split\(""\)\.forEach\(function\(ch\) \{\s*ESCAPED\[ch\.charCodeAt\(0\)\] = 1;\s*\}\);/;
      const match = source.match(init);
      if (!match) throw Error("Unexpected Markdown escape table in " + file);
      const table = Array(256).fill(0);
      for (const char of JSON.parse(match[1])) table[char.charCodeAt(0)] = 1;
      return {contents: source.replace(init, "var ESCAPED = " + literal(table) + ";")};
    });
    // markdown-it uses entities 8, which exports the decoded trie directly.
    builder.onLoad({filter: /[/\\]entities[/\\]dist[/\\]generated[/\\]decode-data-html\.js$/}, async ({path: file}) => {
      const {htmlDecodeTree} = await import(pathToFileURL(file));
      if (!htmlDecodeTree) return;
      return {contents: `export const htmlDecodeTree = ${literal(htmlDecodeTree)};`};
    });
    // parse5 uses entities 9. Only replace the table initializer, keeping
    // the dependency's decoder and its validation rules unchanged.
    builder.onLoad({filter: /[/\\]entities[/\\]dist[/\\]decode\.js$/}, async ({path: file}) => {
      const source = await readFile(file, "utf8");
      const entry = pathToFileURL(file);
      const {htmlDecodeData} = await import(new URL("./generated/decode-data-html.js", entry));
      if (!htmlDecodeData) return;
      const init = "initDecodeData(htmlDecodeData)";
      if (!source.includes(init)) throw Error("Unexpected entities decoder in " + file);
      const {initDecodeData} = await import(new URL("./internal/decode-data-format.js", entry));
      const fields = Object.entries(initDecodeData(htmlDecodeData))
        .map(([key, value]) => `${key}:${literal(value)}`);
      return {contents: source.replace(init, () => `({${fields.join(",")}})`)};
    });
  },
};

const bundle = await build({
  absWorkingDir: dir,
  plugins: [formatTables],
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
