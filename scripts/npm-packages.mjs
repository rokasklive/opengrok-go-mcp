#!/usr/bin/env node
// SPDX-License-Identifier: Apache-2.0
//
// Builds the npm packages from the archives of a release:
//
//   npm/opengrok-go-mcp/package.json  (version and optionalDependencies)
//   npm/opengrok-go-mcp/platforms.json
//   npm/opengrok-go-mcp/bin/opengrok-go-mcp.js
//
// Output:
//
//   <out>/opengrok-go-mcp/                  the package users install
//   <out>/platforms/<platform>-<cpu>/       one package per platform
//
// The archives are the same files the release uploads to GitHub. Their SHA-256
// is checked against checksums.txt before anything is built.

import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const TEMPLATE_DIR = path.join(ROOT, 'npm', 'opengrok-go-mcp');
const VERSION_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;

const USAGE = `Usage: node scripts/npm-packages.mjs --dist <release-assets> --out <dir> --version <x.y.z>

Builds opengrok-go-mcp and one @opengrok-go-mcp/<platform>-<cpu> package per
platform from the release archives in <release-assets>, after checking each
archive against checksums.txt.`;

function fail(message) {
  process.stderr.write(`npm-packages: ${message}\n`);
  process.exit(1);
}

function parseArgs(argv) {
  const args = {};
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--help' || arg === '-h') {
      process.stdout.write(USAGE + '\n');
      process.exit(0);
    }
    if (!['--dist', '--out', '--version'].includes(arg)) {
      fail(`unknown argument ${arg}\n${USAGE}`);
    }
    if (i + 1 >= argv.length) {
      fail(`${arg} needs a value\n${USAGE}`);
    }
    args[arg.slice(2)] = argv[++i];
  }
  for (const name of ['dist', 'out', 'version']) {
    if (!args[name]) {
      fail(`missing --${name}\n${USAGE}`);
    }
  }
  const version = args.version.replace(/^v/, '');
  if (!VERSION_RE.test(version)) {
    fail(`--version ${args.version} is not a semver version that npm accepts (x.y.z or x.y.z-prerelease)`);
  }
  return {
    dist: path.resolve(process.cwd(), args.dist),
    out: path.resolve(process.cwd(), args.out),
    version,
  };
}

function sha256(file) {
  const hash = createHash('sha256');
  hash.update(fs.readFileSync(file));
  return hash.digest('hex');
}

function readChecksums(dist) {
  const file = path.join(dist, 'checksums.txt');
  if (!fs.existsSync(file)) {
    fail(`missing ${file}; the dir must hold the release assets`);
  }
  const sums = new Map();
  for (const line of fs.readFileSync(file, 'utf8').split(/\r?\n/)) {
    const match = line.match(/^([0-9a-fA-F]{64})\s+\*?(.+)$/);
    if (match) {
      sums.set(match[2].trim(), match[1].toLowerCase());
    }
  }
  if (sums.size === 0) {
    fail(`${file} has no checksums`);
  }
  return sums;
}

function archiveNames(platform, cpu, version) {
  const goos = platform === 'win32' ? 'windows' : platform;
  const goarch = cpu === 'x64' ? 'amd64' : cpu;
  return {
    goos,
    goarch,
    file: `opengrok-go-mcp_${version}_${goos}_${goarch}.${platform === 'win32' ? 'zip' : 'tar.gz'}`,
    binary: platform === 'win32' ? 'opengrok-go-mcp.exe' : 'opengrok-go-mcp',
  };
}

function extractBinary(archive, binaryName) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'opengrok-npm-'));
  try {
    if (archive.endsWith('.zip')) {
      try {
        execFileSync('unzip', ['-q', archive, '-d', dir], { stdio: 'pipe' });
      } catch (err) {
        fail(`could not unpack ${path.basename(archive)} with unzip: ${err.message}`);
      }
    } else {
      try {
        execFileSync('tar', ['-xzf', archive, '-C', dir], { stdio: 'pipe' });
      } catch (err) {
        fail(`could not unpack ${path.basename(archive)} with tar: ${err.message}`);
      }
    }
    const found = findFile(dir, binaryName);
    if (!found) {
      fail(`${path.basename(archive)} does not contain ${binaryName}`);
    }
    return fs.readFileSync(found);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

function findFile(dir, name) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const candidate = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      const found = findFile(candidate, name);
      if (found) {
        return found;
      }
    } else if (entry.name === name) {
      return candidate;
    }
  }
  return null;
}

function writeJson(file, value) {
  fs.writeFileSync(file, JSON.stringify(value, null, 2) + '\n');
}

function main() {
  const { dist, out, version } = parseArgs(process.argv.slice(2));
  if (out === ROOT || out === path.parse(out).root) {
    fail(`refusing to replace ${out}`);
  }
  const template = JSON.parse(fs.readFileSync(path.join(TEMPLATE_DIR, 'package.json'), 'utf8'));
  const platforms = JSON.parse(fs.readFileSync(path.join(TEMPLATE_DIR, 'platforms.json'), 'utf8'));
  const checksums = readChecksums(dist);

  const expectedPackages = platforms.map((e) => `@opengrok-go-mcp/${e.platform}-${e.cpu}`);
  const declared = Object.keys(template.optionalDependencies || {});
  if (JSON.stringify([...declared].sort()) !== JSON.stringify([...expectedPackages].sort())) {
    fail(
      'npm/opengrok-go-mcp/package.json optionalDependencies no longer match platforms.json: ' +
        `${declared.join(', ')} vs ${expectedPackages.join(', ')}`
    );
  }

  fs.rmSync(out, { recursive: true, force: true });
  const platformsOut = path.join(out, 'platforms');
  fs.mkdirSync(platformsOut, { recursive: true });

  const license = path.join(ROOT, 'LICENSE');
  const repository = template.repository;
  const homepage = template.homepage;

  for (const entry of platforms) {
    const { goos, goarch, file, binary } = archiveNames(entry.platform, entry.cpu, version);
    const archive = path.join(dist, file);
    if (!fs.existsSync(archive)) {
      fail(`missing release archive ${file}`);
    }
    const want = checksums.get(file);
    if (!want) {
      fail(`checksums.txt has no entry for ${file}`);
    }
    const got = sha256(archive);
    if (got !== want) {
      fail(`checksum mismatch for ${file}: checksums.txt says ${want}, file is ${got}`);
    }
    const pkgName = `@opengrok-go-mcp/${entry.platform}-${entry.cpu}`;
    const pkgDir = path.join(platformsOut, `${entry.platform}-${entry.cpu}`);
    const binDir = path.join(pkgDir, 'bin');
    fs.mkdirSync(binDir, { recursive: true });
    const binaryFile = path.join(binDir, binary);
    fs.writeFileSync(binaryFile, extractBinary(archive, binary));
    fs.chmodSync(binaryFile, 0o755);
    fs.copyFileSync(license, path.join(pkgDir, 'LICENSE'));
    writeJson(path.join(pkgDir, 'package.json'), {
      name: pkgName,
      version,
      description: `The opengrok-go-mcp release binary for ${goos} ${goarch}. Installed automatically by opengrok-go-mcp; do not install it on its own.`,
      license: template.license,
      homepage,
      repository,
      os: [entry.platform],
      cpu: [entry.cpu],
      files: ['bin'],
    });
    process.stdout.write(`built ${pkgName}@${version} from ${file}\n`);
  }

  const mainDir = path.join(out, 'opengrok-go-mcp');
  fs.mkdirSync(path.join(mainDir, 'bin'), { recursive: true });
  const launcher = path.join(mainDir, 'bin', 'opengrok-go-mcp.js');
  fs.copyFileSync(path.join(TEMPLATE_DIR, 'bin', 'opengrok-go-mcp.js'), launcher);
  fs.chmodSync(launcher, 0o755);
  fs.copyFileSync(path.join(TEMPLATE_DIR, 'platforms.json'), path.join(mainDir, 'platforms.json'));
  fs.copyFileSync(path.join(TEMPLATE_DIR, 'README.md'), path.join(mainDir, 'README.md'));
  fs.copyFileSync(license, path.join(mainDir, 'LICENSE'));

  const optionalDependencies = {};
  for (const pkgName of expectedPackages) {
    optionalDependencies[pkgName] = version;
  }
  writeJson(path.join(mainDir, 'package.json'), {
    ...template,
    version,
    optionalDependencies,
  });
  process.stdout.write(`built opengrok-go-mcp@${version}\n`);
}

try {
  main();
} catch (err) {
  fail(err.message);
}
