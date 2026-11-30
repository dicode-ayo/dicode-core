/**
 * container-security-volumes.spec.ts
 *
 * The container security policy rejects dangerous bind mounts before the
 * docker runtime contacts any engine, so these runs fail on the policy even
 * on a host without docker. A Windows drive-letter source is a host path,
 * never a named volume, and is denied under the default policy; /etc is the
 * control case for the POSIX denylist.
 *
 * The allowed_volume_roots cases run on their own daemon, whose roots list a
 * symlink to /etc before /etc/hostname: a source is admitted when any root
 * admits it, so a root matching only through its symlink target must not
 * shadow a later root. That source is fired through its webhook, whose
 * response carries the engine-stage error the run log does not.
 */

import { test, expect, request as pwRequest, type APIRequestContext } from '@playwright/test';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { startIsolatedDaemon, type IsolatedDaemon } from './helpers/dicode-server';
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

test.describe('Container security: allowed_volume_roots', () => {
  test.skip(
    process.platform !== 'linux' ||
      ['/etc/hostname', '/etc/hosts'].some((f) => !fs.existsSync(f) || fs.lstatSync(f).isSymbolicLink()),
    'the fixtures bind-mount /etc/hostname and /etc/hosts, which must be regular files on a Linux host',
  );

  let linkDir = '';
  let daemon: IsolatedDaemon;
  let api: APIRequestContext;

  test.beforeAll(async () => {
    test.setTimeout(60_000);
    linkDir = fs.mkdtempSync(path.join(os.tmpdir(), 'dicode-e2e-roots-'));
    const link = path.join(linkDir, 'etc-link');
    fs.symlinkSync('/etc', link);
    daemon = await startIsolatedDaemon({
      overlay: { container_security: { allowed_volume_roots: [link, '/etc/hostname'] } },
    });
    api = await pwRequest.newContext({ baseURL: daemon.baseURL });
  });

  test.afterAll(async () => {
    await api?.dispose();
    await daemon?.stop();
    if (linkDir) fs.rmSync(linkDir, { recursive: true, force: true });
  });

  test('the default policy denies the /etc/hostname source', async ({ request }) => {
    const run = await fireAndWait(request, 'e2e-tests/volume-etc-hostname');
    expect(runStatus(run)).toBe('failure');
    const log = await runLog(request, runID(run));
    expect(log).toContain('docker.volumes source "/etc/hostname" resolves to sensitive host path "/etc/hostname"');
  });

  test('a later root admits a source an earlier symlinked root denies', async () => {
    const res = await api.post('/hooks/e2e-volume-etc-hostname', {
      headers: { 'Content-Type': 'application/json' },
      data: {},
    });
    const body = (await res.json()) as { status: string; error?: string };
    // Past the policy the run reaches the engine: it succeeds where docker
    // has alpine:3.20, and otherwise fails at an engine stage of the docker
    // runtime (no engine, pull_policy: never without the image, a failed
    // start, or the 10s timeout stopping the container).
    if (body.status !== 'success') {
      expect(body.error ?? '').toMatch(
        /^(pull image |create container: |start container: |attach logs: |container wait: |container exited with code )/,
      );
    }
    expect(body.error ?? '').not.toContain('container security policy');
  });

  test('a sensitive source admitted by no root keeps the denylist message', async () => {
    const run = await fireAndWait(api, 'e2e-tests/volume-etc-hosts');
    expect(runStatus(run)).toBe('failure');
    const log = await runLog(api, runID(run));
    expect(log).toContain('container security policy');
    expect(log).toContain('docker.volumes source "/etc/hosts" resolves to sensitive host path "/etc/hosts"');
    expect(log).toContain("only through that root's symlink target");
  });
});
