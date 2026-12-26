// The fields of the phone's sheets that ask for something (a new agent, a
// to-do, a schedule): full width, 44px high, and in the phone's own pickers.
import { LoaderCircle } from 'lucide-react';
import { useId, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from 'react';
import { useT } from '../lib/i18n';
import { cn, errorMessage } from '../lib/utils';
import { Switch } from '../components/ui/switch';
import { SheetButton } from './PhoneSheet';

type Data = { [key: `data-${string}`]: string | boolean | undefined };
type Labelled = { label: string; hint?: ReactNode } & Data;

const control =
  'w-full min-w-0 rounded-2xl border border-line bg-surface-faint px-3 text-primary placeholder:text-subtle focus:border-focus focus:outline-none disabled:opacity-50';

function Labelling({ id, label, hint, children }: { id: string; label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-1.5">
      <label htmlFor={id} className="px-1 text-caption font-medium text-tertiary">
        {label}
      </label>
      {children}
      {hint && <p className="break-words px-1 text-caption text-subtle">{hint}</p>}
    </div>
  );
}

export function TextField({ label, hint, className, ...props }: Labelled & InputHTMLAttributes<HTMLInputElement>) {
  const id = useId();
  return (
    <Labelling id={id} label={label} hint={hint}>
      <input id={id} className={cn(control, 'h-11 appearance-none', className)} data-phone-field {...props} />
    </Labelling>
  );
}

export function AreaField({ label, hint, className, ...props }: Labelled & TextareaHTMLAttributes<HTMLTextAreaElement>) {
  const id = useId();
  return (
    <Labelling id={id} label={label} hint={hint}>
      <textarea id={id} rows={4} className={cn(control, 'min-h-24 resize-none py-2.5', className)} data-phone-field {...props} />
    </Labelling>
  );
}

export function SelectField({ label, hint, className, children, ...props }: Labelled & SelectHTMLAttributes<HTMLSelectElement>) {
  const id = useId();
  return (
    <Labelling id={id} label={label} hint={hint}>
      <select id={id} className={cn(control, 'h-11', className)} data-phone-field {...props}>
        {children}
      </select>
    </Labelling>
  );
}

// SwitchField is a setting that is on or off: the whole row turns it.
export function SwitchField({ label, hint, checked, onChange, ...rest }: Labelled & { checked: boolean; onChange: (on: boolean) => void }) {
  const id = useId();
  return (
    <label htmlFor={id} className="flex min-h-11 min-w-0 items-center justify-between gap-3 px-1">
      <span className="grid min-w-0 gap-1">
        <span className="text-caption font-medium text-tertiary">{label}</span>
        {hint && <span className="break-words text-caption text-subtle">{hint}</span>}
      </span>
      <Switch id={id} checked={checked} onCheckedChange={onChange} {...rest} />
    </label>
  );
}

// SheetForm is a sheet's form, with Cancel and what it does kept in view
// under fields longer than the sheet, and why it failed above them.
export function SheetForm({ action, disabled, pending, error, onSubmit, onCancel, children, ...rest }: { action: string; disabled?: boolean; pending: boolean; error?: unknown; onSubmit: () => void; onCancel: () => void; children: ReactNode } & Data) {
  const t = useT();
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!pending && !disabled) onSubmit();
      }}
      {...rest}
    >
      {children}
      <div className="sticky -bottom-4 -mx-3 -mb-4 grid gap-2 border-t border-line-faint bg-modal px-3 pb-4 pt-3">
        {!!error && (
          <p className="break-words rounded-2xl border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-body text-rose-200" role="alert">
            {errorMessage(error)}
          </p>
        )}
        <div className="flex gap-2">
          <SheetButton onClick={onCancel}>{t('common.cancel')}</SheetButton>
          <SheetButton type="submit" primary disabled={disabled || pending} icon={pending ? <LoaderCircle className="size-4 animate-spin" /> : undefined} data-phone-submit>
            {action}
          </SheetButton>
        </div>
      </div>
    </form>
  );
}

// ScopeNote says, where actions would be, that this phone may not, and where
// to let it.
export function ScopeNote({ children, ...rest }: { children: ReactNode } & Data) {
  return (
    <p className="px-1 py-1 text-caption text-subtle" {...rest}>
      {children}
    </p>
  );
}
