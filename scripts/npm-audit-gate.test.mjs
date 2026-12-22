import assert from 'node:assert/strict';
import test from 'node:test';
import { evaluateAudit } from './npm-audit-gate.mjs';

test('rejects npm audit output without a vulnerabilities map', () => {
  assert.deepEqual(evaluateAudit({}), {
    allowed: false,
    reason: 'npm audit JSON has no vulnerabilities object',
  });
});

test('accepts a clean audit report', () => {
  assert.deepEqual(evaluateAudit({ vulnerabilities: {} }), {
    allowed: true,
    reason: 'no known vulnerabilities',
  });
});

test('rejects every advisory, including dev-only dependencies', () => {
  const result = evaluateAudit({
    vulnerabilities: {
      parse5: { severity: 'high', isDirect: false, dev: true },
      picomatch: { severity: 'moderate', isDirect: false, dev: true },
    },
  });
  assert.equal(result.allowed, false);
  assert.match(result.reason, /parse5, picomatch/);
});

test('rejects non-object vulnerability data', () => {
  assert.equal(evaluateAudit({ vulnerabilities: [] }).allowed, false);
});
