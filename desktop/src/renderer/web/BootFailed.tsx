import { RotateCw } from 'lucide-react';
import { Logo } from '../components/Logo';
import { Button } from '../components/ui/button';
import { useT } from '../lib/i18n';

// BootFailed is the page when the app couldn't start in this browser (web.tsx):
// why, and a way to try again, where it used to stay blank.
export function BootFailed({ error }: { error: string }) {
  const t = useT();
  return (
    <div className="flex min-h-full items-center justify-center px-5 py-10" data-boot-failed>
      <div className="panel grid w-full max-w-sm gap-4 rounded-2xl p-5">
        <div className="flex items-center gap-3">
          <Logo className="size-8" />
          <h1 className="text-xl font-semibold tracking-tight text-title">{t('web.boot.failedTitle')}</h1>
        </div>
        <p className="text-ui text-muted">{t('web.boot.failedBody')}</p>
        <p className="break-words font-mono text-caption text-subtle">{error}</p>
        <div>
          <Button size="sm" variant="primary" onClick={() => location.reload()}>
            <RotateCw className="size-3.5" /> {t('web.boot.reload')}
          </Button>
        </div>
      </div>
    </div>
  );
}
