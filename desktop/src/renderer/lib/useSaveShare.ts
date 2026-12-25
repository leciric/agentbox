import { useState } from 'react';
import { toast } from 'sonner';
import { api } from './api';
import { useT } from './i18n';
import { errorMessage } from './utils';

// useSaveShare saves what an agent did as one page (api.saveShare), its run
// to play when replay, and says how it went.
export function useSaveShare(ref: string, replay = false) {
  const t = useT();
  const [saving, setSaving] = useState(false);
  const save = async () => {
    setSaving(true);
    try {
      const file = await api.saveShare(ref, replay);
      if (file) {
        toast.success(t('share.saved', { name: file.split(/[\\/]/).pop() ?? file }), {
          description: t('share.savedDetail'),
          action: { label: t('share.show'), onClick: () => void window.agentbox.showShare(file) },
        });
      }
    } catch (err) {
      toast.error(t('share.failed'), { description: errorMessage(err) });
    } finally {
      setSaving(false);
    }
  };
  return { saving, save };
}
