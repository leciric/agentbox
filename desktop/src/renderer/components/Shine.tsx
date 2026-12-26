import { cn } from '../lib/utils';

// Shine is a label with a highlight sweeping across it: what's happening
// right now. With on false it is the label alone, as className has it. The
// highlight is the label again, brighter, behind a window that slides over it
// (styles.css, .chat-shine).
export function Shine({ children, className, title, on = true }: { children: string; className?: string; title?: string; on?: boolean }) {
  return (
    <span title={title} className={cn(className, on && 'chat-shine')}>
      {children}
      {on && <i aria-hidden data-text={children} />}
    </span>
  );
}
