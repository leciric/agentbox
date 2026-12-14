import Svg, { Path } from 'react-native-svg';

// Logo is the AgentBox mark from desktop/build/logo.svg (keep the two in step).
// The outline is the icon's fixed dark; callers put it on the light tile (PairScreen).
export function Logo({ size = 48, color = '#1a1916' }: { size?: number; color?: string }) {
  return (
    <Svg width={size} height={(size * 38) / 36} viewBox="0 0 36 38" fill="none">
      <Path fill="#ff6936" stroke={color} strokeWidth={2.5} strokeLinejoin="round" d="M2 10 18 2 34 10V28L18 36 2 28Z M2 10 18 18 34 10 M18 18V36" />
      <Path stroke={color} strokeWidth={3} d="M7 17v5m6-2v5" />
    </Svg>
  );
}
