/**
 * container-security-volumes.spec.ts
 *
 * The container security policy rejects dangerous bind mounts before the
 * docker runtime contacts any engine, so these runs fail on the policy even
 * on a host without docker. A Windows drive-letter source is a host path,
 * never a named volume, and is denied under the default policy; /etc is the
 * control case for the POSIX denylist.
 */

import { test, expect, type APIRequestContext } from '@playwright/test';
import { Run, runID, runStatus } from './helpers/runs';

async function fireAndWait(request: APIRequestContext, taskID: string): Promise<Run> {
  const res = await request.post(`/api/tasks/${encodeURIComponent(taskID)}/run`, {
    headers: { 'Content-Type': 'application/json' },
  });
  expect(res.ok(), `POST /api/tasks/${taskID}/run: ${res.status()} ${await res.text()}`).toBe(true);
  const { runId } = (await res.json()) as { runId: string };
  expect(runId).toBeTruthy();

  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    const runRes = await request.get(`/api/runs/${runId}`);
    if (runRes.ok()) {
      const run = (await runRes.json()) as Run;
      const s = runStatus(run);
      if (s && s !== 'running') return run;
    }
    await new Promise((r) => setTimeout(r, 300));
  }
  throw new Error(`Run ${runId} for ${taskID} did not finish`);
}

async function runLog(request: APIRequestContext, id: string): Promise<string> {
  const res = await request.get(`/api/runs/${id}/logs`);
  expect(res.ok()).toBe(true);
  const logs = (await res.json()) as Array<{ message: string }>;
  return logs.map((l) => l.message).join('\n');
}

test.describe('Container security: bind-mount sources', () => {
  test('a Windows drive-letter source is denied by the default policy', async ({ request }) => {
    const run = await fireAndWait(request, 'e2e-tests/volume-drive-letter');
    expect(runStatus(run)).toBe('failure');
    const log = await runLog(request, runID(run));
    expect(log).toContain('container security policy');
    expect(log).toContain('docker.volumes source "C:\\\\Users\\\\x" is a Windows drive path');
  });

  test('a sensitive POSIX source is denied by the default policy', async ({ request }) => {
    const run = await fireAndWait(request, 'e2e-tests/volume-posix-sensitive');
    expect(runStatus(run)).toBe('failure');
    const log = await runLog(request, runID(run));
    expect(log).toContain('container security policy');
    expect(log).toContain('docker.volumes source "/etc" resolves to sensitive host path "/etc"');
  });
});
