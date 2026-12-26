// The phone's bottom sheet: what the desktop has on a right-click or shows on
// hover is here behind a ⋯ (MoreButton) that opens one. Every sheet of the
// phone is this one, the actions of a project and of an agent, a project's
// More and the switcher, so all of them close with Escape, a tap outside and
// the phone's back gesture (sheetHistory.ts), keep the focus inside while
// open and give it back to what opened them.
//
// A menu of rows is SheetMenu with a list of SheetItem: adding one to a ⋯ is
// adding an item to its list.
import * as DialogPrimitive from '@radix-ui/react-dialog';
import { Ellipsis, LoaderCircle, type LucideIcon } from 'lucide-react';
import { useEffect, useRef, type ButtonHTMLAttributes, type ReactNode } from 'react';
import { cn } from '../lib/utils';
import { sheets } from './sheetHistory';

type Data = Record<`data-${string}`, string | number | boolean | undefined>;

// open is the prop alone: a sheet opened by a tap and closed by whoever holds it.
export function BottomSheet({ open, onOpenChange, title, action, children, ...rest }: { open: boolean; onOpenChange: (open: boolean) => void; title: ReactNode; action?: ReactNode; children: ReactNode } & Data) {
  const change = useRef(onOpenChange);
  change.current = onOpenChange;
  useEffect(() => (open ? sheets().open(() => change.current(false)) : undefined), [open]);
  const opener = useRef<Element | null>(null);
  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 animate-fade-in bg-scrim backdrop-blur-[2px]" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          className="fixed inset-x-0 bottom-0 z-50 flex max-h-[85dvh] animate-sheet-up flex-col rounded-t-3xl border-t border-line-strong bg-modal pb-[env(safe-area-inset-bottom)] shadow-modal focus:outline-none"
          data-phone-sheet
          {...rest}
          onOpenAutoFocus={() => {
            opener.current = document.activeElement;
          }}
          // Back on what opened it, or, when that went with its screen, on
          // the next screen's title.
          onCloseAutoFocus={(e) => {
            e.preventDefault();
            const from = opener.current;
            const to = from instanceof HTMLElement && from.isConnected && from !== document.body ? from : document.querySelector<HTMLElement>('[data-phone-switch], [data-phone-back]');
            to?.focus();
          }}
        >
          <div className="mx-auto mt-2 h-1 w-10 shrink-0 rounded-full bg-line-strong" />
          <div className="flex min-h-11 shrink-0 items-center gap-2 px-4 pb-1 pt-1">
            <DialogPrimitive.Title className="min-w-0 flex-1 truncate text-heading font-semibold text-title">{title}</DialogPrimitive.Title>
            {action}
          </div>
          <div className="grid min-h-0 grid-cols-[minmax(0,1fr)] content-start gap-4 overflow-y-auto overscroll-contain px-3 pb-4 pt-1">{children}</div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

// MoreButton is the ⋯ that opens a sheet.
export function MoreButton({ label, onClick, ...rest }: { label: string; onClick: () => void } & Data) {
  return (
    <button type="button" aria-label={label} aria-haspopup="dialog" onClick={onClick} className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised" {...rest}>
      <Ellipsis className="size-5" />
    </button>
  );
}

export type SheetItem = { id: string; icon: LucideIcon; label: string; hint?: string; onSelect: () => void };

// SheetMenu is a sheet of rows: choosing one closes it and does it.
export function SheetMenu({ items, onOpenChange, ...sheet }: { open: boolean; onOpenChange: (open: boolean) => void; title: ReactNode; items: SheetItem[] } & Data) {
  return (
    <BottomSheet {...sheet} onOpenChange={onOpenChange}>
      <div className="grid gap-1.5">
        {items.map(({ id, icon: Icon, label, hint, onSelect }) => (
          <SheetRow
            key={id}
            icon={<Icon className="size-4" />}
            hint={hint}
            onClick={() => {
              onOpenChange(false);
              onSelect();
            }}
            data-phone-sheet-item={id}
          >
            {label}
          </SheetRow>
        ))}
      </div>
    </BottomSheet>
  );
}

export function SheetRow({ icon, hint, pending, children, ...rest }: { icon: ReactNode; hint?: string; pending?: boolean; children: ReactNode } & ButtonHTMLAttributes<HTMLButtonElement> & Data) {
  return (
    <button type="button" {...rest} className="flex min-h-14 w-full items-center gap-3 rounded-2xl border border-line bg-surface-faint px-3 py-2 text-left active:bg-surface-raised disabled:opacity-50">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-surface-raised text-secondary">{pending ? <LoaderCircle className="size-4 animate-spin" /> : icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block text-body font-medium text-primary">{children}</span>
        {hint && <span className="block text-caption text-subtle">{hint}</span>}
      </span>
    </button>
  );
}

export function SheetButton({ icon, primary, children, type = 'button', ...rest }: { icon?: ReactNode; primary?: boolean; children: ReactNode; type?: 'button' | 'submit' } & Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'type'> & Data) {
  return (
    <button
      type={type}
      {...rest}
      className={cn(
        'flex min-h-11 flex-1 items-center justify-center gap-2 rounded-full px-4 text-body font-medium disabled:opacity-50',
        primary ? 'bg-brand-500 text-on-brand active:bg-brand-600' : 'border border-line bg-surface-faint text-primary active:bg-surface-raised',
      )}
    >
      {icon}
      {children}
    </button>
  );
}
