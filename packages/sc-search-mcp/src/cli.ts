#!/usr/bin/env node
/**
 * `npx -y sc-search-mcp` entrypoint.
 * STDOUT IS RESERVED FOR THE GO MCP SERVER. This file only writes to stderr.
 */

import { spawn } from "node:child_process";

import { packageVersion, stderrLog } from "./config.js";
import { ensureRuntime } from "./downloader.js";

const PASSTHROUGH_COMMANDS = new Set(["update", "doctor", "remember", "install", "ingest"]);

const usage = `sc-search-mcp ${packageVersion()}

Usage:
  npx -y sc-search-mcp [-- <extra mcp args>]
  npx -y sc-search-mcp update [--db|--all]
  npx -y sc-search-mcp doctor [--json]
  npx -y sc-search-mcp remember <alias|tip|source> ...

Resolves (or downloads, verifies, caches) the sc-search Go runtime, then
spawns it with stdio inherited. Logs and progress go to stderr only.
`;

export function resolveChildArgs(raw: string[]): string[] {
  const first = raw[0];
  if (first !== undefined && PASSTHROUGH_COMMANDS.has(first)) {
    return raw;
  }
  const extras = first === "--" ? raw.slice(1) : raw;
  return ["mcp", ...extras];
}

async function main(): Promise<void> {
  const raw = process.argv.slice(2);
  if (raw.length > 0 && (raw[0] === "--help" || raw[0] === "-h")) {
    process.stderr.write(usage);
    return;
  }
  if (raw.length > 0 && (raw[0] === "--version" || raw[0] === "-v")) {
    stderrLog(`sc-search-mcp ${packageVersion()}`);
    return;
  }
  const childArgs = resolveChildArgs(raw);
  const runtime = await ensureRuntime();
  const child = spawn(runtime.binPath, childArgs, {
    stdio: "inherit",
    env: { ...process.env, SC_SEARCH_DB: runtime.dbPath },
  });

  const forward = (signal: NodeJS.Signals): void => {
    try {
      child.kill(signal);
    } catch {
      // child already exited
    }
  };
  process.on("SIGINT", () => forward("SIGINT"));
  process.on("SIGTERM", () => forward("SIGTERM"));

  child.on("error", (error) => {
    stderrLog(`sc-search-mcp: failed to start ${runtime.binPath}: ${error.message}`);
    process.exit(1);
  });
  child.on("exit", (code, signal) => {
    if (signal) {
      process.exit(signal === "SIGINT" ? 130 : signal === "SIGTERM" ? 143 : 1);
    }
    process.exit(code ?? 1);
  });
}

main().catch((error: unknown) => {
  stderrLog(`sc-search-mcp: ${error instanceof Error ? error.message : String(error)}`);
  process.exit(1);
});
