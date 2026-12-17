import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleCheck, CircleDashed, CircleX, Clock, LoaderCircle, MonitorCog, RotateCcw, ShieldCheck } from 'lucide-react';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type { WSLSetup as Setup, WSLStatus } from '../../preload';
import { useT } from '../lib/i18n';
import { startMachine, useMachineRun } from '../lib/machineRun';
import { appendOutput, cn, errorMessage } from '../lib/utils';
import { CommandBox, SetupLog } from './SettingsView';
import { Button } from './ui/button';
import { Kbd, Notice, Panel } from './ui/card';

// WSLSetup is what Windows shows while AgentBox's WSL distro isn't there to
// talk to. On Windows the whole of AgentBox runs in that distro, daemon
// included, so until it exists there is no daemon for the app to reach, and no
// Setup page to show: this gets Windows ready for WSL 2 and makes the distro
// from the app, and streams what it prints. The daemon it starts is the app's
// to connect to when it finishes (D94). The run goes on in the background
// (lib/machineRun), as a Mac's VMSetup's does.
//
// What stands in the way is `agentbox wsl status --json`'s setup
// (internal/hostwsl/diagnose.go), checked in order: Windows' version, WSL,
// the Virtual Machine Platform, virtualization in the firmware (or a VM's
// nested virtualization), a pending restart. The card shows them as a list,
// and the first that fails with what to do about it: one button behind one
// administrator prompt for everything Windows can fix (`agentbox wsl fix`),
// a restart, or the steps for the BIOS/UEFI or the VM's host. A restart
// started from here is remembered, and after it the card carries on by
// itself: nothing to click through again.
export function WSLSetup({ wsl }: { wsl: WSLStatus }) {
  const t = useT();
  const queryClient = useQueryClient();
  const machine = useMachineRun();
  const pending = machine.state === 'running';
  const lines = machine.lines;
  const error = machine.state === 'failed' ? machine.error : undefined;
  const setup: Setup = wsl.setup ?? { step: wsl.wsl === '' ? 'wsl-missing' : '' };
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['host-setup'] });
  const run = () =>
    void startMachine(undefined, () => {
      toast(t('vm.wsl.toast'), { description: t('vm.setup.toastDescription') });
      void queryClient.invalidateQueries();
    }).finally(() => void refresh());

  // Everything Windows can fix, behind its one administrator prompt. When
  // WSL 2 works at once the distro's setup starts by itself; when Windows
  // has to restart, or the rest is the BIOS's, the card says so from the
  // status it reads again.
  const [fixLines, setFixLines] = useState<string[]>([]);
  const fix = useMutation({
    mutationFn: () => window.agentbox.hostSetup.fixWSL(),
    onMutate: () => setFixLines([]),
    onSuccess: async ({ restart, manual }) => {
      await refresh();
      if (restart || manual) return;
      toast(t('vm.wsl.installed'), { description: t('vm.wsl.installedDescription') });
      run();
    },
  });
  useEffect(() => {
    if (!fix.isPending) return;
    return window.agentbox.hostSetup.onOutput((text) => setFixLines((prev) => appendOutput(prev, text)));
  }, [fix.isPending]);
  const restart = useMutation({
    mutationFn: (firmware: boolean) => window.agentbox.hostSetup.restartWindows(firmware),
  });

  // After a restart setup started, carry on: once, and only with nothing
  // left in the way.
  const resumed = useRef(false);
  useEffect(() => {
    if (resumed.current || !setup.resume || setup.step !== '' || machine.state !== 'idle') return;
    resumed.current = true;
    run();
  });

  const fixButton = (
    <div className="flex flex-wrap items-center gap-2">
      <Button variant="primary" disabled={fix.isPending} onClick={() => fix.mutate()} data-wsl-fix>
        {fix.isPending ? <LoaderCircle className="animate-spin" /> : <ShieldCheck />}
        {setup.step === 'wsl2-unavailable' ? t('vm.wsl.fixAgain') : t('vm.wsl.fix')}
      </Button>
      <span className="text-xs text-subtle">{fix.isPending ? t('vm.wsl.installing') : t('vm.wsl.onePrompt')}</span>
    </div>
  );
  const fixResult = (
    <>
      {fixLines.length > 0 && <SetupLog lines={fixLines} label={t('vm.wsl.log')} />}
      {fix.error && <Notice>{errorMessage(fix.error)}</Notice>}
    </>
  );
  const restartButton = (firmware: boolean) => (
    <Button
      variant={firmware ? 'secondary' : 'primary'}
      disabled={restart.isPending}
      onClick={() => restart.mutate(firmware)}
      data-wsl-restart={firmware ? 'firmware' : 'windows'}
    >
      {restart.isPending && restart.variables === firmware ? <LoaderCircle className="animate-spin" /> : <RotateCcw />}
      {firmware ? t('vm.wsl.restartFirmware') : t('vm.wsl.restartWindows')}
    </Button>
  );
  const commands = (
    <details className="text-ui text-muted">
      <summary className="cursor-pointer select-none">{t('vm.wsl.orPowerShell')}</summary>
      <div className="mt-2 grid gap-2">
        <CommandBox command="wsl --install --no-distribution" />
        <CommandBox command="dism.exe /online /enable-feature /featurename:Microsoft-Windows-Subsystem-Linux /all /norestart" />
        <CommandBox command="dism.exe /online /enable-feature /featurename:VirtualMachinePlatform /all /norestart" />
        <CommandBox command="wsl --update" />
      </div>
    </details>
  );

  let action: ReactNode;
  switch (setup.step) {
    case 'windows-old':
      action = <Notice>{t('vm.wsl.windowsOld', { build: String(setup.build ?? '') })}</Notice>;
      break;
    case 'wsl-missing':
    case 'wsl-old':
    case 'features-off':
    case 'wsl2-unavailable':
      action = (
        <div className="grid gap-2">
          <p className="text-ui text-muted">
            {setup.step === 'wsl-missing'
              ? t('vm.wsl.noWSL')
              : setup.step === 'wsl-old'
                ? t('vm.wsl.oldWSL')
                : setup.step === 'features-off'
                  ? t('vm.wsl.featuresOff')
                  : t('vm.wsl.noWSL2')}
          </p>
          {fixButton}
          {fixResult}
          {setup.step === 'wsl2-unavailable' && <p className="text-ui text-muted">{t('vm.wsl.noWSL2Bios')}</p>}
          {commands}
        </div>
      );
      break;
    case 'restart':
      action = (
        <div className="grid gap-2">
          <Notice tone="warning">{t('vm.wsl.restart')}</Notice>
          <div className="flex flex-wrap items-center gap-2">
            {restartButton(false)}
            <span className="text-xs text-subtle">{t('vm.wsl.saveWork')}</span>
          </div>
          {restart.error && <Notice>{errorMessage(restart.error)}</Notice>}
        </div>
      );
      break;
    case 'firmware-off':
      action = <FirmwareSteps setup={setup} restartButton={restartButton(true)} error={restart.error} />;
      break;
    case 'nested-off':
      action = <NestedSteps vm={setup.vm ?? ''} />;
      break;
    default:
      action = (
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="primary" disabled={pending} onClick={() => run()} data-wsl-init>
            {pending ? <LoaderCircle className="animate-spin" /> : <MonitorCog />}
            {wsl.exists ? t('vm.wsl.finish') : t('vm.wsl.setUp')}
          </Button>
          <span className="text-xs text-subtle">
            {pending ? t('vm.wsl.takesAWhile') : setup.resume ? t('vm.wsl.resuming') : t('vm.wsl.noPassword')}
          </span>
        </div>
      );
  }
  const ready = setup.step === '' || setup.step === 'wsl2-unavailable';
  // "Not set up" is what this whole card says; anything else (a WSL 1
  // distro, a missing Linux binary) is worth showing on its own.
  const otherProblem = ready && wsl.problem && !(!wsl.exists && wsl.problem.includes("isn't set up")) ? wsl.problem : '';
  return (
    <Panel className="grid gap-3 p-4" data-wsl-setup={setup.step || (wsl.exists ? 'repair' : 'create')}>
      <div className="flex items-start gap-3">
        <MonitorCog className="mt-0.5 size-5 shrink-0 text-brand-400" />
        <div className="grid min-w-0 gap-1">
          <h2 className="text-heading font-medium text-primary">{t('vm.wsl.title')}</h2>
          <p className="text-ui text-muted">
            {t('vm.wsl.description', { name: wsl.name, path: `\\\\wsl.localhost\\${wsl.name}` })}
          </p>
        </div>
      </div>
      <Checklist wsl={wsl} setup={setup} />
      {action}
      {(lines.length > 0 || pending) && <SetupLog lines={lines} label={t('vm.wsl.log')} />}
      {error && <Notice>{error}</Notice>}
      {otherProblem && !pending && !error && lines.length === 0 && <Notice tone="warning">{otherProblem}</Notice>}
      {ready && (
        <div className="grid gap-2">
          <p className="text-ui text-muted">{t('vm.wsl.orTerminal')}</p>
          <CommandBox command="agentbox wsl init" />
        </div>
      )}
    </Panel>
  );
}

type RowState = 'ok' | 'bad' | 'pending' | 'todo';

// The order the steps are checked in, the blockers each row stands for.
const rows = [
  ['windows-old'],
  ['wsl-missing', 'wsl-old'],
  ['features-off'],
  ['firmware-off', 'nested-off'],
  ['restart'],
] as const;

// Checklist is the steps, each done, failing, waiting for the restart, or
// still to check once the one failing is fixed.
function Checklist({ wsl, setup }: { wsl: WSLStatus; setup: Setup }) {
  const t = useT();
  const at = rows.findIndex((r) => (r as readonly string[]).includes(setup.step));
  const blocked = at === -1 ? rows.length : at;
  const state = (row: number): RowState => (row < blocked ? 'ok' : row === blocked ? 'bad' : 'todo');
  const wslState: RowState = setup.restart && wsl.wsl === '' && state(1) === 'ok' ? 'pending' : state(1);
  const vmpState: RowState = setup.vmpFeature === 'pending' && state(2) === 'ok' ? 'pending' : state(2);
  const items: [string, RowState, string?][] = [
    [t('vm.wsl.check.windows'), state(0)],
    [t('vm.wsl.check.wsl'), wslState, wsl.wsl && wslState === 'ok' ? `WSL ${wsl.wsl}` : undefined],
    [t('vm.wsl.check.platform'), vmpState],
    [setup.vm ? t('vm.wsl.check.nested', { vm: setup.vm }) : t('vm.wsl.check.firmware'), state(3)],
  ];
  if (setup.restart || setup.step === 'restart') items.push([t('vm.wsl.check.restart'), 'pending']);
  items.push([t('vm.wsl.check.distro', { name: wsl.name }), wsl.exists ? 'ok' : 'todo']);
  return (
    <ol className="grid gap-1.5 rounded-xl border border-line-faint px-3.5 py-2.5" data-wsl-checklist>
      {items.map(([label, s, note]) => (
        <li key={label} className="flex items-center gap-2 text-ui" data-state={s}>
          <StateIcon state={s} />
          <span className={cn(s === 'todo' ? 'text-subtle' : 'text-secondary')}>{label}</span>
          {note && <span className="text-xs text-subtle">{note}</span>}
          {s === 'pending' && <span className="text-xs text-amber-300">{t('vm.wsl.check.afterRestart')}</span>}
        </li>
      ))}
    </ol>
  );
}

function StateIcon({ state }: { state: RowState }) {
  switch (state) {
    case 'ok':
      return <CircleCheck className="size-4 shrink-0 text-emerald-400" />;
    case 'bad':
      return <CircleX className="size-4 shrink-0 text-rose-400" />;
    case 'pending':
      return <Clock className="size-4 shrink-0 text-amber-300" />;
    default:
      return <CircleDashed className="size-4 shrink-0 text-subtle" />;
  }
}

// FirmwareSteps is how to turn virtualization on in the BIOS/UEFI settings:
// how to get there (a button, when Windows can restart into them), what the
// setting is called for this computer's processor, and that the card
// carries on by itself afterwards.
function FirmwareSteps({ setup, restartButton, error }: { setup: Setup; restartButton: ReactNode; error: unknown }) {
  const t = useT();
  const setting =
    setup.cpu === 'intel' ? t('vm.wsl.firmware.intel') : setup.cpu === 'amd' ? t('vm.wsl.firmware.amd') : t('vm.wsl.firmware.either');
  return (
    <div className="grid gap-2" data-wsl-firmware>
      <Notice>{t('vm.wsl.firmware.off')}</Notice>
      <ol className="grid list-decimal gap-1.5 pl-5 text-ui text-muted">
        <li>
          {setup.firmwareSettings ? t('vm.wsl.firmware.restartInto') : t('vm.wsl.firmware.restartKey')}{' '}
          <span className="inline-flex flex-wrap gap-1">
            {['F2', 'Del', 'F10', 'F12', 'Esc', 'F1'].map((k) => (
              <Kbd key={k}>{k}</Kbd>
            ))}
          </span>
          <p className="mt-0.5 text-xs text-subtle">{t('vm.wsl.firmware.keys')}</p>
        </li>
        <li>{setting}</li>
        <li>{t('vm.wsl.firmware.save')}</li>
        <li>{t('vm.wsl.firmware.carryOn')}</li>
      </ol>
      {setup.firmwareSettings && (
        <div className="flex flex-wrap items-center gap-2">
          {restartButton}
          <span className="text-xs text-subtle">{t('vm.wsl.firmware.restartNote')}</span>
        </div>
      )}
      {error ? <Notice>{errorMessage(error)}</Notice> : null}
    </div>
  );
}

// NestedSteps is what the host of a Windows that is a VM has to do for WSL 2
// to run in it: nested virtualization, from the host, with the VM off.
function NestedSteps({ vm }: { vm: string }) {
  const t = useT();
  const how: Record<string, ReactNode> = {
    'Hyper-V': (
      <>
        <p>{t('vm.wsl.nested.hyperv')}</p>
        <CommandBox command="Set-VMProcessor -VMName <name> -ExposeVirtualizationExtensions $true" />
      </>
    ),
    VMware: <p>{t('vm.wsl.nested.vmware')}</p>,
    VirtualBox: <p>{t('vm.wsl.nested.virtualbox')}</p>,
    Parallels: <p>{t('vm.wsl.nested.parallels')}</p>,
    'QEMU/KVM': <p>{t('vm.wsl.nested.kvm')}</p>,
  };
  return (
    <div className="grid gap-2 text-ui text-muted" data-wsl-nested>
      <Notice>{t('vm.wsl.nested.off', { vm: vm || t('vm.wsl.nested.host') })}</Notice>
      {how[vm] ?? <p>{t('vm.wsl.nested.other')}</p>}
      <p>{t('vm.wsl.nested.carryOn')}</p>
    </div>
  );
}
