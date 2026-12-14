import { cn } from '../lib/utils';

// Logo is AgentBox's mark: the sidebar's, and the web app's sign-in page's. It is drawn from
// desktop/build/logo.svg (keep the two in step): the mark keeps its ink strokes in both appearances.
export function Logo({ className }: { className?: string }) {
  return (
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 38" fill="none" className={cn('size-8 shrink-0 text-on-bright', className)} aria-hidden>
      <path fill="#ff6936" stroke="currentColor" strokeWidth="2.5" strokeLinejoin="round" d="M2 10 18 2 34 10V28L18 36 2 28Z M2 10 18 18 34 10 M18 18V36" />
      <path stroke="currentColor" strokeWidth="3" d="M7 17v5m6-2v5" />
    </svg>
  );
}
