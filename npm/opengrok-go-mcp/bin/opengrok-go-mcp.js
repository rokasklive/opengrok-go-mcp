#!/usr/bin/env node
// SPDX-License-Identifier: Apache-2.0
'use strict';

// Starts the release binary for this operating system and CPU. The binary is
// in one optional package per platform (see platforms.json), installed next to
// this package. When that package is missing, or the platform is not one of
// the six release targets, the error says how to install another way.

const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');

const PLATFORMS = require('../platforms.json');

function platformEntry(platform, arch) {
  return PLATFORMS.find((entry) => entry.platform === platform && entry.cpu === arch);
}

function packageName(entry) {
  return `@opengrok-go-mcp/${entry.platform}-${entry.cpu}`;
}

function binaryName(entry) {
  return entry.platform === 'win32' ? 'opengrok-go-mcp.exe' : 'opengrok-go-mcp';
}

function unsupportedPlatformMessage(platform, arch) {
  const supported = PLATFORMS.map((entry) => `${entry.platform}-${entry.cpu}`).join(', ');
  return (
    `opengrok-go-mcp has no binary for ${platform}-${arch}. Supported platforms: ${supported}.\n` +
    'Install it with Go instead: ' +
    'go install github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@latest\n' +
    'Or download a release archive from https://github.com/rokasklive/opengrok-go-mcp/releases.'
  );
}

function missingPackageMessage(entry, version) {
  const pkg = packageName(entry);
  return (
    `The optional package ${pkg}@${version} is not installed, so the opengrok-go-mcp binary is missing.\n` +
    'Reinstall opengrok-go-mcp without --omit=optional or --no-optional so npm downloads it, ' +
    `or install ${pkg}@${version} yourself. ` +
    'Another option is Go: go install github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@latest'
  );
}

// resolveBinary finds the platform package through Node's module resolution, so
// the launcher works with npm, pnpm and yarn layouts alike.
function resolveBinary(entry, version, resolve) {
  const resolvePackage = resolve || require.resolve;
  const pkg = packageName(entry);
  let manifest;
  try {
    manifest = resolvePackage(`${pkg}/package.json`);
  } catch (err) {
    throw new Error(missingPackageMessage(entry, version));
  }
  const binary = path.join(path.dirname(manifest), 'bin', binaryName(entry));
  if (!fs.existsSync(binary)) {
    throw new Error(
      `${pkg}@${version} is installed, but ${binary} is missing. Reinstall opengrok-go-mcp to download it again.`
    );
  }
  return binary;
}

function main(argv) {
  const args = argv || process.argv.slice(2);
  const entry = platformEntry(process.platform, process.arch);
  if (!entry) {
    process.stderr.write(unsupportedPlatformMessage(process.platform, process.arch) + '\n');
    return 1;
  }
  const version = require('../package.json').version;
  let binary;
  try {
    binary = resolveBinary(entry, version);
  } catch (err) {
    process.stderr.write(err.message + '\n');
    return 1;
  }
  if (process.platform !== 'win32') {
    try {
      fs.accessSync(binary, fs.constants.X_OK);
    } catch (err) {
      // Some npm versions drop the executable bit from files that are not a
      // package's own bin entry. Put it back before starting the binary.
      try {
        fs.chmodSync(binary, 0o755);
      } catch (chmodErr) {
        // Starting the binary below reports the permission error.
      }
    }
  }
  const result = spawnSync(binary, args, { stdio: 'inherit' });
  if (result.error) {
    process.stderr.write(`Failed to start ${binary}: ${result.error.message}\n`);
    return 1;
  }
  if (result.signal) {
    process.kill(process.pid, result.signal);
    return 1;
  }
  return result.status === null ? 1 : result.status;
}

if (require.main === module) {
  process.exitCode = main();
}

module.exports = {
  platformEntry,
  packageName,
  binaryName,
  unsupportedPlatformMessage,
  missingPackageMessage,
  resolveBinary,
  main,
};
