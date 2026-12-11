import assert from "node:assert/strict";
import test from "node:test";

import { assetName, detectPlatform } from "../platform.js";

test("detectPlatform maps supported OS/arch pairs", () => {
  assert.equal(detectPlatform("darwin", "arm64").tag, "mac64");
  assert.equal(detectPlatform("darwin", "x64").tag, "mac-intel");
  assert.equal(detectPlatform("win32", "x64").tag, "win64");
  assert.equal(detectPlatform("win32", "arm64").tag, "win-arm64");
  assert.equal(detectPlatform("linux", "x64").tag, "linux-x64");
  assert.equal(detectPlatform("linux", "arm64").tag, "linux-arm64");
  assert.equal(detectPlatform("win32", "x64").binaryName, "sc-search.exe");
});

test("detectPlatform rejects unsupported targets", () => {
  assert.throws(() => detectPlatform("freebsd", "x64"), /unsupported platform/);
  assert.throws(() => detectPlatform("linux", "ia32"), /unsupported platform/);
});

test("assetName matches release packaging", () => {
  assert.equal(assetName("0.2.0", "mac64"), "sc-search-0.2.0-mac64.zip");
});
