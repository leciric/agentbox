import { EyeOff } from 'lucide-react';
import type { ReactNode } from 'react';
import { setNavHidden, type NavId } from '../lib/hiddenNav';
import { useT } from '../lib/i18n';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from './ui/context-menu';

// HideNavMenu gives a navigation entry (its children) a right-click
// menu with Hide. Hidden entries come back from Settings → General
// (lib/hiddenNav.ts, per computer).
export function HideNavMenu({ id, children }: { id: NavId; children: ReactNode }) {
  const t = useT();
  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>
        <div className="contents">{children}</div>
      </ContextMenuTrigger>
      <ContextMenuContent>
        <ContextMenuItem icon={EyeOff} onSelect={() => setNavHidden(id, true)} data-hide-nav={id}>
          {t('nav.hide')}
        </ContextMenuItem>
      </ContextMenuContent>
    </ContextMenu>
  );
}
