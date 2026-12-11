/** Platform mapping shared by the downloader and its tests. */

export type PlatformTag =
  | "win64"
  | "win-arm64"
  | "mac64"
  | "mac-intel"
  | "linux-x64"
  | "linux-arm64";

export interface PlatformInfo {
  tag: PlatformTag;
  os: NodeJS.Platform;
  arch: string;
  binaryName: "sc-search" | "sc-search.exe";
}

/** detectPlatform maps Node's platform/arch pair to the Release label. */
export function detectPlatform(
  platform: NodeJS.Platform = process.platform,
  arch: string = process.arch,
): PlatformInfo {
  if (platform === "win32") {
    if (arch === "x64") return { tag: "win64", os: platform, arch, binaryName: "sc-search.exe" };
    if (arch === "arm64") return { tag: "win-arm64", os: platform, arch, binaryName: "sc-search.exe" };
  }
  if (platform === "darwin") {
    if (arch === "arm64") return { tag: "mac64", os: platform, arch, binaryName: "sc-search" };
    if (arch === "x64") return { tag: "mac-intel", os: platform, arch, binaryName: "sc-search" };
  }
  if (platform === "linux") {
    if (arch === "x64") return { tag: "linux-x64", os: platform, arch, binaryName: "sc-search" };
    if (arch === "arm64") return { tag: "linux-arm64", os: platform, arch, binaryName: "sc-search" };
  }
  throw new Error(`sc-search-mcp: unsupported platform ${platform}/${arch}`);
}

/** assetName matches scripts/package_release.sh and .github/workflows/release.yml. */
export function assetName(version: string, tag: PlatformTag): string {
  return `sc-search-${version}-${tag}.zip`;
}
