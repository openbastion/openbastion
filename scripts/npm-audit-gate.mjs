#!/usr/bin/env node

import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

/**
 * Fail closed on every npm advisory. There are no temporary allow-lists:
 * dependency remediation belongs in the lockfile, not in an exception.
 */
export function evaluateAudit(audit) {
  const vulnerabilities = audit?.vulnerabilities;
  if (!vulnerabilities || typeof vulnerabilities !== 'object' || Array.isArray(vulnerabilities)) {
    return { allowed: false, reason: 'npm audit JSON has no vulnerabilities object' };
  }

  const names = Object.keys(vulnerabilities).sort();
  if (names.length === 0) return { allowed: true, reason: 'no known vulnerabilities' };
  return { allowed: false, reason: 'unresolved npm advisories: ' + names.join(', ') };
}

function main() {
  try {
    JSON.parse(readFileSync('package-lock.json', 'utf8'));
  } catch (error) {
    console.error('npm audit gate: cannot read a valid package-lock.json: ' + error.message);
    process.exitCode = 1;
    return;
  }

  const result = spawnSync('npm', ['audit', '--json'], {
    encoding: 'utf8',
    maxBuffer: 16 * 1024 * 1024,
  });
  if (result.error) {
    console.error('npm audit gate: could not execute npm audit: ' + result.error.message);
    process.exitCode = 1;
    return;
  }

  let audit;
  try {
    audit = JSON.parse(result.stdout);
  } catch {
    console.error('npm audit gate: npm audit did not return valid JSON');
    if (result.stderr) console.error(result.stderr.trim());
    process.exitCode = 1;
    return;
  }

  const names = Object.keys(audit.vulnerabilities ?? {});
  if (result.status !== 0 && names.length === 0) {
    console.error('npm audit gate: FAIL — npm audit exited non-zero without a vulnerability report (registry or audit failure)');
    if (result.stderr) console.error(result.stderr.trim());
    process.exitCode = 1;
    return;
  }

  const decision = evaluateAudit(audit);
  if (decision.allowed) {
    console.log('npm audit gate: PASS — no known vulnerabilities');
    return;
  }

  console.error('npm audit gate: FAIL — ' + decision.reason);
  console.error('npm audit exit status: ' + (result.status ?? 'unknown'));
  if (result.stderr) console.error(result.stderr.trim());
  process.exitCode = 1;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) main();
