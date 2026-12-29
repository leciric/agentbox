import { useQuery } from '@tanstack/react-query';
import { Server } from 'lucide-react';
import type { ReactNode } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { t as translate, useT } from '../lib/i18n';
import { allowsPlace, goesWithComputers, isComputerId, toggleAllComputers, togglePlace, type PlaceChoices } from '../lib/profilePlaces';
import { ChoiceChip } from './ChoiceChip';

// PlaceChips is which places a profile's projects, or one project's, may use
// and the one new agents go to: a tick allows a place, the star makes it the
// default, as AccountProfiles does with accounts. A hub isn't itself chosen,
// its pools are, under its name.

export type ChoosablePlace = { id: string; name: string; hub?: string; away: boolean; gone: boolean };

// usePlacesQuery is every place the daemon lists (GET /v1/places).
export function usePlacesQuery() {
  return useQuery({ queryKey: ['places'], queryFn: api.places, staleTime: 15_000, refetchInterval: 60_000, retry: false });
}

// usePlaceList is them as what can be chosen: the computers, then each hub's
// pools.
export function usePlaceList(): ChoosablePlace[] {
  const t = useT();
  return (usePlacesQuery().data?.places ?? []).flatMap((p): ChoosablePlace[] =>
    p.kind === 'hub'
      ? p.pools.map((pool) => ({ id: pool.id, name: pool.name, hub: p.state === 'gone' ? undefined : p.name, away: pool.state !== 'online', gone: pool.state === 'gone' }))
      : [{ id: p.id, name: p.self ? p.name || t('placement.local') : p.name, away: p.state !== 'online', gone: p.state === 'gone' }],
  );
}

// placesSummary names the places allowed, the default first.
export function placesSummary(choices: PlaceChoices, all: ChoosablePlace[], t: typeof translate): string {
  const nameOf = (id: string) => all.find((p) => p.id === id)?.name ?? id.replace(/^(pool|machine:connect|machine):/, '');
  const on = all.filter((p) => allowsPlace(choices, p.id) && p.id !== choices.default && !(choices.allComputers && goesWithComputers(choices, p.id))).map((p) => p.name);
  const others = [...(choices.allComputers ? [t(isComputerId(choices.default) ? 'placement.everyOtherComputer' : 'placement.everyComputer')] : []), ...on];
  return others.length ? t('accounts.profiles.summaryAlso', { account: nameOf(choices.default), others: others.join(', ') }) : nameOf(choices.default);
}

export function PlaceChips({ choices, who, onPatch }: { choices: PlaceChoices; who: string; onPatch: (patch: T.UpdateProfilePlaces) => void }) {
  const t = useT();
  const all = usePlaceList();
  const known = all.map((p) => p.id);
  const hubs = [...new Set(all.flatMap((p) => (p.hub ? [p.hub] : [])))];
  // What a profile still names though it is connected no more, to take it out.
  const gone = all.filter((p) => p.gone && allowsPlace(choices, p.id));
  const chip = (p: ChoosablePlace) => {
    const on = allowsPlace(choices, p.id);
    const toggle = togglePlace(choices, p.id, known);
    return (
      <ChoiceChip
        key={p.id}
        id={p.id}
        name={p.name}
        on={on}
        isDefault={on && choices.default === p.id}
        allowLabel={t('placement.allow', { who, place: p.name })}
        defaultLabel={t('placement.makeDefault', { who, place: p.name })}
        defaultTip={choices.default === p.id ? t('placement.isDefault') : t('placement.makeDefaultShort')}
        lastOne={t('placement.lastOne')}
        onToggle={toggle && (() => onPatch(toggle))}
        onDefault={() => onPatch({ default: p.id })}
      >
        {p.away && !p.gone && <span className="ml-1 text-caption text-subtle">{t('computers.route.offline')}</span>}
      </ChoiceChip>
    );
  };
  return (
    <div className="min-w-0" data-place-choices>
      <Row title={t('placement.computers')}>
        <div className="flex min-w-0 flex-wrap gap-1.5">{all.filter((p) => !p.hub && !p.gone).map(chip)}</div>
        <label className="flex min-w-0 items-start gap-2 text-caption text-subtle">
          <input type="checkbox" className="mt-0.5 accent-brand-500" checked={choices.allComputers} onChange={() => onPatch(toggleAllComputers(choices, known))} data-all-computers />
          <span className="min-w-0">
            <span className="text-secondary">{t('placement.allComputers')}</span> · {t('placement.allComputersNote')}
          </span>
        </label>
      </Row>
      {hubs.map((hub) => (
        <Row
          key={hub}
          title={
            <span className="flex min-w-0 items-center gap-1.5" title={hub}>
              <Server className="size-3.5 shrink-0 text-subtle" />
              <span className="truncate">{hub}</span>
            </span>
          }
        >
          <div className="flex min-w-0 flex-wrap gap-1.5">{all.filter((p) => p.hub === hub).map(chip)}</div>
        </Row>
      ))}
      {gone.length > 0 && (
        <Row title={t('placement.gone')}>
          <div className="flex min-w-0 flex-wrap gap-1.5" data-places-gone={gone.length}>{gone.map(chip)}</div>
        </Row>
      )}
    </div>
  );
}

function Row({ title, children }: { title: ReactNode; children: ReactNode }) {
  return (
    <div className="grid min-w-0 gap-1.5 border-b border-line-faint py-2.5 last:border-b-0 sm:grid-cols-[10rem_minmax(0,1fr)] sm:gap-3">
      <div className="min-w-0 truncate pt-1 text-ui font-medium text-title">{title}</div>
      <div className="grid min-w-0 gap-2">{children}</div>
    </div>
  );
}
