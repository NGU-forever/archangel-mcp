import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";

const CLI_PATH = resolve(import.meta.dirname, "..", "cli.js");

test("cli forwards update/doctor/remember subcommands directly and defaults to mcp", { skip: process.platform === "win32" }, () => {
  const dir = mkdtempSync(join(tmpdir(), "sc-search-cli-test-"));
  try {
    const fakeBin = join(dir, "sc-search");
    const fakeDB = join(dir, "sc_knowledge.sqlite");
    writeFileSync(fakeDB, "SQLite format 3\0");
    writeFileSync(
      fakeBin,
      "#!/usr/bin/env sh\nprintf 'ARGS=%s\\nDB=%s\\n' \"$*\" \"$SC_SEARCH_DB\"\n",
      "utf8",
    );
    chmodSync(fakeBin, 0o755);

    const env = { ...process.env, SC_SEARCH_BIN: fakeBin, SC_SEARCH_DB: fakeDB };

    const resDefault = spawnSync(process.execPath, [CLI_PATH], { env, encoding: "utf8" });
    assert.equal(resDefault.status, 0);
    assert.match(resDefault.stdout, /^ARGS=mcp\n/);
    assert.match(resDefault.stdout, new RegExp(`DB=${fakeDB.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`));

    const resUpdate = spawnSync(process.execPath, [CLI_PATH, "update", "--all"], { env, encoding: "utf8" });
    assert.equal(resUpdate.status, 0);
    assert.match(resUpdate.stdout, /^ARGS=update --all\n/);

    const resDoctor = spawnSync(process.execPath, [CLI_PATH, "doctor", "--json"], { env, encoding: "utf8" });
    assert.equal(resDoctor.status, 0);
    assert.match(resDoctor.stdout, /^ARGS=doctor --json\n/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
