import { cn } from '../lib/utils';

// Logo is AgentBox's mark: the sidebar's, and the web app's sign-in page's. It is the approved logo
// from desktop/build/logo.svg (keep the two in step): fixed colours, and a cream halo that lets it
// read on dark. Its eyes blink now and then (.brand-eyes in styles.css, off under reduced motion).
export function Logo({ className }: { className?: string }) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="-1 0 38 38"
      fill="#ff6936"
      stroke="#191915"
      strokeWidth="2.5"
      strokeLinejoin="round"
      className={cn('size-8 shrink-0', className)}
      aria-hidden
    >
      <path stroke="#faf8ef" strokeWidth="4" d="M2 10 18 2 34 10V28L18 36 2 28Z" />
      <path d="M2 10 18 2 34 10V28L18 36 2 28Z M2 10 18 18 34 10 M18 18V36" />
      <g className="brand-eyes" strokeWidth="3">
        <path d="M7 17v5" />
        <path d="M13 20v5" />
      </g>
    </svg>
  );
}
