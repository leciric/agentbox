import Svg, { G, Path } from 'react-native-svg';

// Logo is the AgentBox mark from desktop/build/logo.svg (keep the two in step): fixed colours and a
// cream halo, so it reads on the phone app's dark background.
export function Logo({ size = 48 }: { size?: number }) {
  return (
    <Svg width={size} height={size} viewBox="-1 0 38 38" fill="#ff6936" stroke="#191915" strokeWidth={2.5} strokeLinejoin="round">
      <Path stroke="#faf8ef" strokeWidth={4} d="M2 10 18 2 34 10V28L18 36 2 28Z" />
      <Path d="M2 10 18 2 34 10V28L18 36 2 28Z M2 10 18 18 34 10 M18 18V36" />
      <G strokeWidth={3}>
        <Path d="M7 17v5" />
        <Path d="M13 20v5" />
      </G>
    </Svg>
  );
}
