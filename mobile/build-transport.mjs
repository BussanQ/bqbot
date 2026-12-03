// Build the pinned native transport into the files consumed by Xcode or Gradle.
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync } from "node:fs";
import { delimiter, dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));
const platform = process.argv[2];
const targets = {
  ios: ["-target=ios,iossimulator", "-iosversion=15.0", "mobile/ios/App/Chatlink.xcframework"],
  android: ["-target=android", "-androidapi=24", "mobile/android/app/libs/chatlink.aar"],
};
if (!Object.hasOwn(targets, platform)) throw Error("选择 ios 或 android 构建移动端网络库。");
const [target, version, output] = targets[platform];
const tools = join(root, "build", "mobile-tools");
mkdirSync(tools, { recursive: true });
mkdirSync(dirname(join(root, output)), { recursive: true });
execFileSync("go", ["mod", "download", "github.com/tailscale/tailcat"], { cwd: root, stdio: "inherit" });
const deps = execFileSync("go", ["list", "-m", "-f", "{{.Dir}}", "github.com/tailscale/tailcat"], { cwd: root, encoding: "utf8" }).trim();
const tags = readFileSync(join(deps, "build-tags.txt"), "utf8").trim();
const env = { ...process.env, PATH: tools + delimiter + process.env.PATH };
const run = args => execFileSync("go", args, { cwd: root, env, stdio: "inherit" });
run(["build", "-o", join(tools, process.platform === "win32" ? "gobind.exe" : "gobind"), "golang.org/x/mobile/cmd/gobind"]);
run(["tool", "gomobile", "bind", target, version, "-tags=" + tags, "-ldflags=-s -w", "-o", output, "./mobile/chatlink"]);
