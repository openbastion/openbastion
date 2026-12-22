import assert from 'node:assert/strict';
import test from 'node:test';
import { evaluateAudit } from './npm-audit-gate.mjs';

test('accepts an audit report with no vulnerabilities', () => {
  assert.deepEqual(evaluateAudit({ vulnerabilities: {} }), {
    allowed: true,
    reason: 'no known vulnerabilities',
    packages: [],
  });
});

test('rejects every reported vulnerability, including dev-only advisories', () => {
  const result = evaluateAudit({
    vulnerabilities: {
      picomatch: {
        severity: 'high',
        via: [{
          name: 'picomatch',
          url: 'https://github.com/advisories/GHSA-fc5q-39xc-vjpf',
        }],
        nodes: ['node_modules/picomatch'],
      },
    },
  }, {
    packages: {
      'node_modules/picomatch': { version: '4.0.7', dev: true },
    },
  }, new Date('2026-11-18T12:00:00Z'));

  assert.equal(result.allowed, false);
});

test('rejects an audit report without a vulnerabilities object', () => {
  assert.equal(evaluateAudit({}).allowed, false);
});

test('rejects a malformed vulnerabilities collection', () => {
  assert.equal(evaluateAudit({ vulnerabilities: [] }).allowed, false);
});
