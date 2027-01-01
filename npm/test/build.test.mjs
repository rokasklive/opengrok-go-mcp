// SPDX-License-Identifier: Apache-2.0

import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '..', '..');
const script = path.join(repo, 'scripts', 'npm-packages.mjs');
const template = path.join(repo, 'npm', 'opengrok-go-mcp');
const platforms = JSON.parse(fs.readFileSync(path.join(template, 'platforms.json'), 'utf8'));

const missingTools = ['tar', 'zip', 'unzip'].filter((tool) => spawnSync(tool, ['--version']).error);
const skip =
  process.platform === 'win32'
    ? 'the fixtures use shell scripts and the sh tools'
    : missingTools.length
      ? `needs ${missingTools.join(', ')}`
      : false;

function archiveName(platform, cpu, version) {
  const goos = platform === 'win32' ? 'windows' : platform;
  const goarch = cpu === 'x64' ? 'amd64' : cpu;
  const ext = platform === 'win32' ? 'zip' : 'tar.gz';
  return `opengrok-go-mcp_${version}_${goos}_${goarch}.${ext}`;
}

function binaryName(platform) {
  return platform === 'win32' ? 'opengrok-go-mcp.exe' : 'opengrok-go-mcp';
}

function binaryContent(platform, cpu) {
  if (platform === 'win32') {
    return `fake binary for win32-${cpu}\n`;
  }
  return `#!/bin/sh\nprintf "fake binary ${platform}-${cpu}: %s\\n" "$*"\nexit 9\n`;
}

function sha256(file) {
  return createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

function makeDist(dist, version) {
  fs.mkdirSync(dist, { recursive: true });
  const sums = [];
  for (const { platform, cpu } of platforms) {
    const stage = fs.mkdtempSync(path.join(os.tmpdir(), 'opengrok-archive-'));
    try {
      const binary = binaryName(platform);
      fs.writeFileSync(path.join(stage, binary), binaryContent(platform, cpu), { mode: 0o755 });
      const file = archiveName(platform, cpu, version);
      const archive = path.join(dist, file);
      if (platform === 'win32') {
        const packed = spawnSync('zip', ['-q', archive, binary], { cwd: stage, encoding: 'utf8' });
        assert.equal(packed.status, 0, packed.stderr);
      } else {
        const packed = spawnSync('tar', ['-czf', archive, '-C', stage, binary], { encoding: 'utf8' });
        assert.equal(packed.status, 0, packed.stderr);
      }
      sums.push(`${sha256(archive)}  ${file}`);
    } finally {
      fs.rmSync(stage, { recursive: true, force: true });
    }
  }
  fs.writeFileSync(path.join(dist, 'checksums.txt'), sums.join('\n') + '\n');
}

function runBuild(args) {
  return spawnSync(process.execPath, [script, ...args], { encoding: 'utf8' });
}

function withTempDir(fn) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'opengrok-npm-test-'));
  try {
    return fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

test('builds the main package and one package per platform from release archives', { skip }, () => {
  withTempDir((dir) => {
    const version = '1.2.3';
    const dist = path.join(dir, 'release-assets');
    const out = path.join(dir, 'npm-dist');
    makeDist(dist, version);

    const result = runBuild(['--dist', dist, '--out', out, '--version', version]);
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /built opengrok-go-mcp@1\.2\.3/);

    const mainDir = path.join(out, 'opengrok-go-mcp');
    const mainPkg = JSON.parse(fs.readFileSync(path.join(mainDir, 'package.json'), 'utf8'));
    assert.equal(mainPkg.version, version);
    assert.deepEqual(mainPkg.bin, { 'opengrok-go-mcp': 'bin/opengrok-go-mcp.js' });
    const expectedDeps = Object.fromEntries(platforms.map(({ platform, cpu }) => [`@opengrok-go-mcp/${platform}-${cpu}`, version]));
    assert.deepEqual(mainPkg.optionalDependencies, expectedDeps);
    assert.ok(fs.existsSync(path.join(mainDir, 'platforms.json')));
    assert.ok(fs.existsSync(path.join(mainDir, 'README.md')));
    assert.deepEqual(fs.readFileSync(path.join(mainDir, 'LICENSE')), fs.readFileSync(path.join(repo, 'LICENSE')));
    assert.ok(fs.statSync(path.join(mainDir, 'bin', 'opengrok-go-mcp.js')).mode & 0o111);

    for (const { platform, cpu } of platforms) {
      const pkgDir = path.join(out, 'platforms', `${platform}-${cpu}`);
      const pkg = JSON.parse(fs.readFileSync(path.join(pkgDir, 'package.json'), 'utf8'));
      assert.equal(pkg.name, `@opengrok-go-mcp/${platform}-${cpu}`);
      assert.equal(pkg.version, version);
      assert.deepEqual(pkg.os, [platform]);
      assert.deepEqual(pkg.cpu, [cpu]);
      assert.deepEqual(pkg.files, ['bin']);
      const binary = path.join(pkgDir, 'bin', binaryName(platform));
      assert.equal(fs.readFileSync(binary, 'utf8'), binaryContent(platform, cpu));
      if (platform !== 'win32') {
        assert.ok(fs.statSync(binary).mode & 0o111, `${platform}-${cpu} binary must be executable`);
      }
      assert.deepEqual(fs.readFileSync(path.join(pkgDir, 'LICENSE')), fs.readFileSync(path.join(repo, 'LICENSE')));
    }
  });
});

test(
  'the built main package starts the built binary for this platform',
  { skip: skip || (process.platform === 'win32' ? 'uses a shell script as the binary' : false) },
  () => {
    withTempDir((dir) => {
      const version = '1.2.3';
      const dist = path.join(dir, 'release-assets');
      const out = path.join(dir, 'npm-dist');
      makeDist(dist, version);
      const result = runBuild(['--dist', dist, '--out', out, '--version', version]);
      assert.equal(result.status, 0, result.stderr);

      const nodeModules = path.join(dir, 'app', 'node_modules');
      fs.cpSync(path.join(out, 'opengrok-go-mcp'), path.join(nodeModules, 'opengrok-go-mcp'), { recursive: true });
      const entry = platforms.find((p) => {
        const expectedPlatform = { darwin: 'darwin', linux: 'linux', win32: 'win32' }[process.platform];
        return p.platform === expectedPlatform && p.cpu === process.arch;
      });
      assert.ok(entry, `no release platform for ${process.platform}-${process.arch}`);
      fs.cpSync(
        path.join(out, 'platforms', `${entry.platform}-${entry.cpu}`),
        path.join(nodeModules, '@opengrok-go-mcp', `${entry.platform}-${entry.cpu}`),
        { recursive: true }
      );
      const launcher = path.join(nodeModules, 'opengrok-go-mcp', 'bin', 'opengrok-go-mcp.js');
      const ran = spawnSync(process.execPath, [launcher, 'alpha', 'beta'], { encoding: 'utf8' });
      assert.equal(ran.status, 9, ran.stderr);
      assert.equal(ran.stdout, `fake binary ${entry.platform}-${entry.cpu}: alpha beta\n`);
    });
  }
);

test('rejects an archive whose checksum does not match', { skip }, () => {
  withTempDir((dir) => {
    const version = '1.2.3';
    const dist = path.join(dir, 'release-assets');
    const out = path.join(dir, 'npm-dist');
    makeDist(dist, version);
    const archive = path.join(dist, archiveName('linux', 'x64', version));
    fs.appendFileSync(archive, 'tampered');
    const result = runBuild(['--dist', dist, '--out', out, '--version', version]);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /checksum mismatch for opengrok-go-mcp_1\.2\.3_linux_amd64\.tar\.gz/);
  });
});

test('rejects a missing release archive and a bad version', { skip }, () => {
  withTempDir((dir) => {
    const version = '1.2.3';
    const dist = path.join(dir, 'release-assets');
    const out = path.join(dir, 'npm-dist');
    makeDist(dist, version);
    fs.rmSync(path.join(dist, archiveName('darwin', 'arm64', version)));
    const missing = runBuild(['--dist', dist, '--out', out, '--version', version]);
    assert.notEqual(missing.status, 0);
    assert.match(missing.stderr, /missing release archive opengrok-go-mcp_1\.2\.3_darwin_arm64\.tar\.gz/);

    const bad = runBuild(['--dist', dist, '--out', out, '--version', '1.2']);
    assert.notEqual(bad.status, 0);
    assert.match(bad.stderr, /not a semver version/);
  });
});
