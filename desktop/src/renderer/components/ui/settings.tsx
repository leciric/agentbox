import { useState, type HTMLAttributes, type ReactNode } from 'react';
import { cn } from '../../lib/utils';
import { useT } from '../../lib/i18n';
import { Panel } from './card';

// The one shape every setting in the app takes, on Settings and on a project's
// Overview alike: a group is a heading over one panel, and each setting in it
// is a row, divided from the next by a hairline rather than boxed in a panel of
// its own.

// SettingsGroup is a titled section: its heading and what the group has in
// common sit above the panel, so the rows inside only say what is their own.
export function SettingsGroup({
  title,
  description,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section className={cn('grid grid-cols-[minmax(0,1fr)] gap-2.5', className)}>
      <header className="px-1">
        <h2 className="text-body font-bold text-title">{title}</h2>
        {description && <p className="mt-0.5 text-caption leading-relaxed text-subtle">{description}</p>}
      </header>
      <Panel className="divide-y divide-line-faint border-line-vivid">{children}</Panel>
    </section>
  );
}

// SettingRow is one setting: its name and what it means on the left, and its
// control in a column of the same width in every row, so the controls of a
// group line up and the sentences beside them wrap at the same place. A control
// too wide for that column — a text box with buttons, a long choice, a grid of
// fields — goes in children instead, full width under the description, where
// anything the row has to say after the fact (an error, a job) goes too.
//
// The description is one plain line: what the setting does. Anything more —
// how it works, what it costs, who it reaches and when — is details, folded
// behind "More" so a group can be read down its first lines.
export function SettingRow({
  label,
  htmlFor,
  description,
  details,
  control,
  children,
  className,
  ...props
}: {
  label: ReactNode;
  htmlFor?: string;
  description?: ReactNode;
  details?: ReactNode;
  control?: ReactNode;
  children?: ReactNode;
} & Omit<HTMLAttributes<HTMLDivElement>, 'children'>) {
  const t = useT();
  const Label = htmlFor ? 'label' : 'div';
  const [more, setMore] = useState(false);
  return (
    // Its own width, not the window's, decides whether the control goes beside
    // the words: in v2's narrow right-hand panel a window-wide breakpoint put
    // a 256px control beside them and pushed the row past the panel's edge.
    <div className={cn('@container grid grid-cols-[minmax(0,1fr)] gap-3 px-5 py-4', className)} {...props}>
      <div className="flex flex-col gap-3 @lg:flex-row @lg:items-start @lg:gap-6">
        <div className="min-w-0 flex-1">
          <Label htmlFor={htmlFor} className="block text-ui font-medium text-primary">
            {label}
          </Label>
          {description && (
            <div className="mt-1 text-caption leading-relaxed text-subtle">
              {description}
              {details && (
                <>
                  {' '}
                  <button
                    type="button"
                    aria-expanded={more}
                    data-setting-more
                    onClick={() => setMore((open) => !open)}
                    className="rounded text-tertiary underline decoration-line-strong underline-offset-2 transition hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400"
                  >
                    {more ? t('settings.row.less') : t('settings.row.more')}
                  </button>
                </>
              )}
            </div>
          )}
          {details && more && <div className="mt-1.5 grid gap-1.5 text-caption leading-relaxed text-subtle">{details}</div>}
        </div>
        {control && <div className="flex min-w-0 shrink-0 items-center @lg:w-64 @lg:justify-end">{control}</div>}
      </div>
      {children}
    </div>
  );
}

// SettingNote is a line a row adds under its control: how the choice stands
// now, a warning, or why saving it failed.
export function SettingNote({ tone = 'muted', className, children }: { tone?: 'muted' | 'warning' | 'error'; className?: string; children: ReactNode }) {
  return (
    <p
      role={tone === 'error' ? 'alert' : undefined}
      className={cn(
        'min-w-0 break-words text-caption leading-relaxed',
        { muted: 'text-subtle', warning: 'text-amber-300', error: 'text-rose-300' }[tone],
        className,
      )}
    >
      {children}
    </p>
  );
}
