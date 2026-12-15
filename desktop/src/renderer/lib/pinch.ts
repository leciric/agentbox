// pinchView is the view a two-finger pinch makes: the scale grows with the
// distance between the fingers, and the point of the picture that was
// between them when the pinch began stays between them as they move.
// Midpoints are in pixels from the box's centre; the view is unclamped
// (ZoomableImage clamps it). See components/ZoomableImage.tsx.
export type PinchView = { scale: number; x: number; y: number };

export function pinchView(from: PinchView, start: { x: number; y: number; dist: number }, now: { x: number; y: number; dist: number }): PinchView {
  const scale = (from.scale * now.dist) / (start.dist || 1);
  // The picture's point under the first midpoint, in fitted pixels from its centre.
  const u = (start.x - from.x) / from.scale;
  const v = (start.y - from.y) / from.scale;
  return { scale, x: now.x - u * scale, y: now.y - v * scale };
}
