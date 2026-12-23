import { useEffect, useRef } from 'react';
import { cn } from '../lib/utils';

// blinkEvery is how long the eyes stay open.
const blinkEvery = 6000;

// Use the geometry from desktop/build/logo.svg without the launcher icon's
// cream under-stroke. At UI sizes it leaves pale pixels along the diagonals.
// Keep the open seams unfilled or their implicit closing edge cuts a hole in the top face.
export function Logo({ className }: { className?: string }) {
  const eyes = useRef<SVGGElement>(null);
  useEffect(() => {
    const timer = setInterval(() => {
      if (!document.documentElement.hasAttribute('data-blurred')) eyes.current?.setAttribute('data-blink', '');
    }, blinkEvery);
    return () => clearInterval(timer);
  }, []);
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
      <path d="M2 10 18 2 34 10V28L18 36 2 28Z" />
      <path fill="none" d="M2 10 18 18 34 10 M18 18V36" />
      <g ref={eyes} className="brand-eyes" strokeWidth="3" onAnimationEnd={() => eyes.current?.removeAttribute('data-blink')}>
        <path d="M7 17v5" />
        <path d="M13 20v5" />
      </g>
    </svg>
  );
}
