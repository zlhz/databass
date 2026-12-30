// Stage a fresh UPK project from an allowlist. Never copy local data or the Windows client directory.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const win = process.platform === "win32";
const cli = process.env.UGCLI || "ugcli";
const cache =
  process.env.DATABASS_CLIENT_CACHE || join(tmpdir(), "databass-mysql-rpm");
const build = process.argv[2] || "1";
if (!/^[1-9][0-9]{0,3}$/.test(build)) throw Error("构建号应在 1 到 9999 之间");
const run = (tool, args, cwd, env = process.env) =>
  execFileSync(tool, args, { cwd, env, stdio: "inherit", windowsHide: true });
const dir = (p) => {
  mkdirSync(p, { recursive: true });
  return p;
};
const front = join(root, "frontend"),
  back = join(root, "backend");
const stage = mkdtempSync(join(dir(join(root, "bin")), "ugos-"));
const common = dir(join(stage, "rootfs_common"));
const manifest = readFileSync(join(root, "ugos/project.yaml"), "utf8");
const version = manifest.match(/^version: (\S+)$/m)?.[1];
if (
  !version ||
  !readFileSync(join(back, "main.go"), "utf8").includes('"' + version + '"')
)
  throw Error("UGOS 和服务版本不一致");
writeFileSync(join(stage, "project.yaml"), manifest);
const icon = readFileSync(join(root, "ugos/icon.png"));
if (
  icon.readUInt32BE(0) !== 0x89504e47 ||
  icon.readUInt32BE(16) !== 256 ||
  icon.readUInt32BE(20) !== 256
)
  throw Error("需要 256 × 256 的 PNG 图标");
writeFileSync(join(common, "icon.png"), icon);
const npm = (...args) => run(process.execPath, args, front);
npm("node_modules/vue-tsc/bin/vue-tsc.js", "--noEmit");
npm(
  "node_modules/vite/bin/vite.js",
  "build",
  "--mode",
  "ugos",
  "--outDir",
  join(common, "www"),
);
// Rebuild embedded assets too, so an old dist directory cannot enter the executable.

npm("node_modules/vite/bin/vite.js", "build");
const rpmHashes = {
  x86_64: "0ac7c9e3a0193b65286dad7a97ecdec663dbe52b697c3bf131bbf80dd09fa51f",
  aarch64: "6a72d3ae33691fe5726f6e2800515718f3d5941510d27270cb84b6245ee99682",
};
// EL9 MySQL uses the classic ncurses ABI. Use private Debian 12 libraries for NAS images without it.
const debian = [
  [
    "n/ncurses/libncurses6_6.4-4",
    "72300f09f02669c06c99b641ea795d52300ec7eb65eaccddf7bc3b72934f0ef5",
    "bb5013fc7f24f3ed740d50449bfea3fb4ffce1e33787b6bc7f82ea3d377bc03c",
  ],
  [
    "n/ncurses/libtinfo6_6.4-4",
    "072d908f38f51090ca28ca5afa3b46b2957dc61fe35094c0b851426859a49a51",
    "baef0f6776f84c7eed4f1146d6e5774689567dad43216894d41da02e6608e4b3",
  ],
  [
    "g/gcc-12/libstdc++6_12.2.0-14+deb12u1",
    "5cd3171216d4ab0fc911cfe9c35509bf2dd8f47761c43b7f6a4296701551a24d",
    "26e138c677a985775331373828a6c286c551ff397cb735d00e2383cb273d1cb2",
  ],
  [
    "g/gcc-12/gcc-12-base_12.2.0-14+deb12u1",
    "1896a2aacf4ad681ff5eacc24a5b0ca4d5d9c9b9c9e4b6de5197bc1e116ea619",
    "674cf6cba6d432bd200c45fe866c1652c7a53523cc2e7a613e05bc4abf7b5440",
  ],
];
const tar = win ? "tar.exe" : "bsdtar";
function verified(url, hash) {
  const file = join(cache, url.split("/").at(-1));
  if (!existsSync(file))
    run(
      "curl",
      [
        "--proto",
        "=https",
        "--proto-redir",
        "=https",
        "-fSL",
        "--retry",
        "2",
        "-o",
        file,
        url,
      ],
      cache,
    );
  const bytes = readFileSync(file);
  if (createHash("sha256").update(bytes).digest("hex") !== hash)
    throw Error("校验失败 " + file);
  return bytes;
}
function member(input, path) {
  const result = execFileSync(tar, ["-xOf", "-", path], {
    input,
    maxBuffer: 32 * 1024 * 1024,
    windowsHide: true,
  });
  if (!result.length) throw Error("未找到 " + path);
  return result;
}
function libraries(parent, arch, cpu) {
  const lib = dir(join(parent, "lib")),
    licenses = dir(join(parent, "licenses"));
  const files = [
    [
      [
        "./lib/" + cpu + "-linux-gnu/libncurses.so.6.4",
        join(lib, "libncurses.so.6"),
      ],
    ],
    [
      [
        "./lib/" + cpu + "-linux-gnu/libtinfo.so.6.4",
        join(lib, "libtinfo.so.6"),
      ],
      ["./usr/share/doc/libtinfo6/copyright", join(licenses, "ncurses.txt")],
    ],
    [
      [
        "./usr/lib/" + cpu + "-linux-gnu/libstdc++.so.6.0.30",
        join(lib, "libstdc++.so.6"),
      ],
    ],
    [["./usr/share/doc/gcc-12-base/copyright", join(licenses, "gcc.txt")]],
  ];
  for (const [i, [name, x64, arm]] of debian.entries()) {
    const deb = verified(
      "https://deb.debian.org/debian/pool/main/" + name + "_" + arch + ".deb",
      arch === "amd64" ? x64 : arm,
    );
    const contents = member(deb, "data.tar.xz");
    for (const [from, to] of files[i])
      writeFileSync(to, member(contents, from));
  }
}
dir(cache);
for (const [arch, cpu] of [
  ["amd64", "x86_64"],
  ["arm64", "aarch64"],
]) {
  const folder = dir(join(stage, "rootfs_" + arch, "bin"));
  run(
    "go",
    [
      "build",
      "-trimpath",
      "-ldflags=-s -w",
      "-o",
      join(folder, "databass"),
      ".",
    ],
    back,
    { ...process.env, GOOS: "linux", GOARCH: arch, CGO_ENABLED: "0" },
  );
  const filename = "mysql-community-client-8.4.9-1.el9." + cpu + ".rpm";
  const rpm = verified(
    "https://repo.mysql.com/yum/mysql-8.4-community/el/9/" +
      cpu +
      "/" +
      filename,
    rpmHashes[cpu],
  );
  const extract = (name, dest) =>
    writeFileSync(dest, member(rpm, "./usr/" + name));
  libraries(dirname(folder), arch, cpu);
  for (const name of ["mysql", "mysqldump"])
    extract("bin/" + name, join(folder, name));
  for (const name of ["mysql", "mysqldump", "databass"]) {
    const target = join(folder, name);
    const elf = readFileSync(target);
    if (
      elf.readUInt32BE(0) !== 0x7f454c46 ||
      elf.readUInt16LE(18) !== (arch === "amd64" ? 62 : 183)
    )
      throw Error("架构错误 " + target);
    chmodSync(target, 0o755);
  }
  const licenses = dir(join(stage, "rootfs_" + arch, "licenses/mysql"));
  for (const name of ["LICENSE", "README"])
    extract("share/doc/mysql-community-client/" + name, join(licenses, name));
}
console.log("UGOS project:", stage);
run(cli, ["check"], stage);
if (process.platform === "linux") {
  run(cli, ["pack", "--arch", "all", "--build", build], stage);
  console.log("UPK:", join(stage, "build_dir", "pkgs", "upk"));
} else
  console.log(
    "已完成本机检查。安装测试请使用 Linux 在上述工程目录中执行 ugcli pack --arch all --build " +
      build +
      "，并先确认 bin 文件的执行权限。",
  );
