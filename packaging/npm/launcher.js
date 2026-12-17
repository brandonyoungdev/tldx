#!/usr/bin/env node
"use strict";

// Runs the tldx binary from the platform package npm installed alongside this
// one (see optionalDependencies in package.json).

const { spawn } = require("node:child_process");
const os = require("node:os");

const pkg = `tldx-${process.platform}-${process.arch}`;
const exe = process.platform === "win32" ? "tldx.exe" : "tldx";

let binary;
try {
  binary = require.resolve(`${pkg}/bin/${exe}`);
} catch {
  console.error(
    `tldx: the package ${pkg} is not installed.\n` +
      "Either this platform has no prebuilt binary, or npm ran with optional dependencies disabled.\n" +
      "Other ways to install: https://github.com/brandonyoungdev/tldx#installation"
  );
  process.exit(1);
}

const child = spawn(binary, process.argv.slice(2), { stdio: "inherit" });

// MCP clients stop a server by signalling the process they started, which is
// this one, so pass signals on. A terminal sends Ctrl+C to both processes, so
// in that case only wait for the child.
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) {
  process.on(signal, () => {
    if (signal === "SIGINT" && process.stdin.isTTY) return;
    child.kill(signal);
  });
}

child.on("error", (err) => {
  console.error(`tldx: could not run ${binary}: ${err.message}`);
  process.exit(1);
});

child.on("exit", (code, signal) => {
  process.exit(signal ? 128 + os.constants.signals[signal] : code);
});
