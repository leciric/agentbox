import { useEffect, type Dispatch, type SetStateAction } from 'react';
import { choiceFor, type RepoChoice } from './repoPicker';

// useChoiceFollowsAccount drops a repository picked from another account's
// list once account is the one searched, whether the user chose it or the
// default changed elsewhere. held keeps the choice while it is being cloned.
export function useChoiceFollowsAccount(setChoice: Dispatch<SetStateAction<RepoChoice>>, account: string, held: boolean) {
  useEffect(() => {
    if (!held) setChoice((choice) => choiceFor(choice, account));
  }, [setChoice, account, held]);
}
