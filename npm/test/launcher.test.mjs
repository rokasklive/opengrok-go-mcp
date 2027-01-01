// SPDX-License-Identifier: Apache-2.0

import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '..', '..');
const template = path.join(repo, 'npm', 'opengrok-go-mcp');
const launcherPath = path.join(template, 'bin', 'opengrok-go-mcp.js');
const require = createRequire(import.meta.url);
const launcher = require(launcherPath);

test('maps Node platforms and CPUs to the six release packages', () => {
  const expected = [
    ['darwin', 'arm64', '@opengrok-go-mcp/darwin-arm64', 'opengrok-go-mcp'],
    ['darwin', 'x64', '@opengrok-go-mcp/darwin-x64', 'opengrok-go-mcp'],
    ['linux', 'arm64', '@opengrok-go-mcp/linux-arm64', 'opengrok-go-mcp'],
    ['linux', 'x64', '@opengrok-go-mcp/linux-x64', 'opengrok-go-mcp'],
    ['win32', 'arm64', '@opengrok-go-mcp/win32-arm64', 'opengrok-go-mcp.exe'],
    ['win32', 'x64', '@opengrok-go-mcp/win32-x64', 'opengrok-go-mcp.exe'],
  ];
  for (const [platform, cpu, pkg, binary] of expected) {
    const entry = launcher.platformEntry(platform, cpu);
    assert.ok(entry, `${platform}-${cpu} must be supported`);
    assert.equal(launcher.packageName(entry), pkg);
    assert.equal(launcher.binaryName(entry), binary);
  }
  assert.equal(launcher.platformEntry('freebsd', 'x64'), undefined);
});

test('unsupported platform message names the alternatives', () => {
  const message = launcher.unsupportedPlatformMessage('freebsd', 'x64');
  assert.match(message, /no binary for freebsd-x64/);
  assert.match(message, /darwin-arm64/);
  assert.match(message, /win32-x64/);
  assert.match(message, /go install github\.com\/rokasklive\/opengrok-go-mcp/);
  assert.match(message, /releases/);
});

test('missing optional package says how to download it', () => {
  const entry = launcher.platformEntry('linux', 'x64');
  assert.throws(
    () =>
      launcher.resolveBinary(entry, '1.2.3', () => {
        throw new Error('MODULE_NOT_FOUND');
      }),
    (err) => {
      assert.match(err.message, /@opengrok-go-mcp\/linux-x64@1\.2\.3 is not installed/);
      assert.match(err.message, /--omit=optional/);
      assert.match(err.message, /go install/);
      return true;
    }
  );
});

test('resolveBinary finds the binary next to the platform manifest', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'opengrok-launcher-'));
  try {
    const pkg = path.join(dir, 'node_modules', '@opengrok-go-mcp', 'linux-x64');
    fs.mkdirSync(path.join(pkg, 'bin'), { recursive: true });
    const manifest = path.join(pkg, 'package.json');
    fs.writeFileSync(manifest, '{}');
    const binary = path.join(pkg, 'bin', 'opengrok-go-mcp');
    fs.writeFileSync(binary, 'binary');
    const entry = launcher.platformEntry('linux', 'x64');
    assert.equal(launcher.resolveBinary(entry, '1.2.3', () => manifest), binary);

    fs.rmSync(binary);
    assert.throws(() => launcher.resolveBinary(entry, '1.2.3', () => manifest), /is installed, but .* is missing/);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

function installFakePackages(dir, { binary = true } = {}) {
  const main = path.join(dir, 'node_modules', 'opengrok-go-mcp');
  fs.mkdirSync(path.join(main, 'bin'), { recursive: true });
  fs.copyFileSync(path.join(template, 'platforms.json'), path.join(main, 'platforms.json'));
  fs.copyFileSync(launcherPath, path.join(main, 'bin', 'opengrok-go-mcp.js'));
  fs.writeFileSync(path.join(main, 'package.json'), JSON.stringify({ name: 'opengrok-go-mcp', version: '1.2.3' }));
  const entry = launcher.platformEntry(process.platform, process.arch);
  const pkg = path.join(dir, 'node_modules', '@opengrok-go-mcp', `${entry.platform}-${entry.cpu}`);
  fs.mkdirSync(path.join(pkg, 'bin'), { recursive: true });
  fs.writeFileSync(path.join(pkg, 'package.json'), JSON.stringify({ name: launcher.packageName(entry), version: '1.2.3' }));
  if (binary) {
    const file = path.join(pkg, 'bin', launcher.binaryName(entry));
    fs.writeFileSync(file, '#!/bin/sh\nprintf "fake args: %s\\n" "$*"\nexit 7\n');
    fs.chmodSync(file, 0o755);
  }
  return path.join(main, 'bin', 'opengrok-go-mcp.js');
}

test(
  'starts the platform binary, passes arguments and keeps its exit code',
  { skip: process.platform === 'win32' ? 'uses a shell script as the fake binary' : false },
  () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'opengrok-launcher-'));
    try {
      const bin = installFakePackages(dir);
      const result = spawnSync(process.execPath, [bin, '--help', 'setup'], { encoding: 'utf8' });
      assert.equal(result.status, 7, result.stderr);
      assert.equal(result.stdout, 'fake args: --help setup\n');
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  }
);

test(
  'missing platform package prints the install advice and exits 1',
  { skip: process.platform === 'win32' ? 'uses a shell script as the fake binary' : false },
  () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'opengrok-launcher-'));
    try {
      const bin = installFakePackages(dir);
      const entry = launcher.platformEntry(process.platform, process.arch);
      fs.rmSync(path.join(dir, 'node_modules', '@opengrok-go-mcp', `${entry.platform}-${entry.cpu}`), {
        recursive: true,
        force: true,
      });
      const result = spawnSync(process.execPath, [bin], { encoding: 'utf8' });
      assert.equal(result.status, 1);
      assert.match(result.stderr, /--omit=optional/);
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  }
);
