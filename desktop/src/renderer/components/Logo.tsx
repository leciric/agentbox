import { cn } from '../lib/utils';

// Logo is AgentBox's mark: the sidebar's, and the web app's sign-in page's. It is drawn from
// desktop/build/logo.svg (keep the two in step), with the app icon's fixed dark outline on its light
// tile in both themes: the tile, not an inverted outline, is what keeps it legible on dark.
export function Logo({ className }: { className?: string }) {
  return (
    <span className={cn('flex size-8 shrink-0 items-center justify-center rounded-[22%] bg-[#f7f5f0]', className)}>
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 38" fill="none" className="h-[62%] w-auto" aria-hidden>
        <path fill="#ff6936" stroke="#1a1916" strokeWidth="2.5" strokeLinejoin="round" d="M2 10 18 2 34 10V28L18 36 2 28Z M2 10 18 18 34 10 M18 18V36" />
        <path stroke="#1a1916" strokeWidth="3" d="M7 17v5m6-2v5" />
      </svg>
    </span>
  );
}
