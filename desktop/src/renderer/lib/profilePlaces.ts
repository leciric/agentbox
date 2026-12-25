// Where a profile's projects may run their agents (T.ProfilePlaces), or a
// project's when it chooses for itself (T.ProjectPlaces): which places are
// allowed, and the one new agents go to. Every computer can be allowed at
// once, those added later too; a hub's pools are allowed one by one. The
// default is always an allowed place, so what turns one off moves the default
// in the same change, and the last one stays on.
import type * as T from '../../shared/api';

export type PlaceChoices = Pick<T.ProfilePlaces, 'allComputers' | 'allowed' | 'default'>;

// isComputerId: a computer's id, not a pool's.
export function isComputerId(id: string): boolean {
  return id === 'local' || id.startsWith('machine:');
}

export function allowsPlace(places: PlaceChoices, id: string): boolean {
  return (places.allComputers && isComputerId(id)) || places.allowed.includes(id);
}

// togglePlace turns one place on or off. known is every place's id there is
// to choose, in the order drawn. Turning one computer off, with every one
// allowed, keeps the others by name. Undefined when it is the last one on.
export function togglePlace(places: PlaceChoices, id: string, known: string[]): T.UpdateProfilePlaces | undefined {
  if (!allowsPlace(places, id)) return { allowed: [...places.allowed, id] };
  const on = [...new Set([...known.filter((k) => allowsPlace(places, k)), ...places.allowed])];
  const rest = on.filter((k) => k !== id);
  if (rest.length === 0) return undefined;
  const all = places.allComputers && !isComputerId(id);
  return {
    ...(all === places.allComputers ? {} : { allComputers: all }),
    allowed: all ? rest.filter((k) => !isComputerId(k)) : rest,
    ...(places.default === id ? { default: rest[0] } : {}),
  };
}

// toggleAllComputers allows every computer, or, turned off, those there are
// now by name.
export function toggleAllComputers(places: PlaceChoices, known: string[]): T.UpdateProfilePlaces {
  if (!places.allComputers) return { allComputers: true, allowed: places.allowed.filter((k) => !isComputerId(k)) };
  return { allComputers: false, allowed: [...new Set([...known.filter(isComputerId), ...places.allowed, places.default])] };
}
