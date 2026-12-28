// The user's say on what a connector may run on this computer (a stdio MCP
// server, like Roblox Studio's): what it would run, as this computer has it,
// and approving exactly that. In VM mode the VM's supervisor keeps the
// approvals and runs the commands (internal/hostcmd), on its own socket, which
// nothing in the VM can connect to: the daemon in there can't approve one. The
// daemon does both where it runs on this computer itself, and on Windows, from
// AgentBox's WSL distro.
import http from 'node:http';
import { ipcMain } from 'electron';
import type * as T from '../shared/api';
import { HostConnectorsPath } from '../shared/api.ts';
import { t } from '../shared/i18n/index.ts';
import { isLocal } from './connection';
import { request } from './daemon';
import { linuxVM, vmSocket } from './vmmode';

function onSupervisor(method: string, path: string, body?: unknown): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const req = http.request({ socketPath: vmSocket, path, method, timeout: 20_000, headers: { 'Content-Type': 'application/json' } }, (res) => {
      let text = '';
      res.setEncoding('utf8');
      res.on('data', (chunk: string) => (text += chunk));
      res.on('end', () => resolve({ status: res.statusCode ?? 0, body: text }));
      res.on('error', reject);
    });
    req.on('timeout', () => req.destroy(new Error(t('web.main.hostConnectorSlow'))));
    req.on('error', reject);
    req.end(body === undefined ? undefined : JSON.stringify(body));
  });
}

async function call(method: string, path: string, body?: unknown): Promise<T.HostConnector> {
  // Another computer's AgentBox: its commands run there, and are approved
  // there.
  if (!isLocal()) throw new Error(t('web.main.hostConnectorElsewhere'));
  const inVM = linuxVM();
  const res = await (inVM ? onSupervisor(method, path, body) : request(method, path, body));
  let answer: (T.HostConnector & { error?: string }) | undefined;
  try {
    answer = JSON.parse(res.body) as T.HostConnector & { error?: string };
  } catch {
    // Not one of ours: a supervisor from before this has no such route.
  }
  if (res.status === 200 && answer) return answer;
  if (answer?.error) throw new Error(answer.error);
  throw new Error(inVM ? t('web.main.hostConnectorOldVM') : `HTTP ${res.status}`);
}

ipcMain.handle('connector:host', (_event, id: string) => call('GET', `${HostConnectorsPath}/${encodeURIComponent(id)}`));
ipcMain.handle('connector:approve', (_event, id: string, shown: T.ApproveHostConnectorRequest) =>
  call('POST', `${HostConnectorsPath}/${encodeURIComponent(id)}/approve`, { fingerprint: shown.fingerprint, path: shown.path }),
);
