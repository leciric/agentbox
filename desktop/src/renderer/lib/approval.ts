import type * as T from '../../shared/api';
import type { MessageKey } from '../../shared/i18n';

// approvalHeading is what the card of something AgentBox asks the user
// (permission.approval) says it is about. A secret whose only change is being
// managed by the lead goes nowhere new, so its card doesn't say it does.
export function approvalHeading(permission: T.ChatPermission): MessageKey {
  switch (permission.approval) {
    case 'project':
      return 'chat.permission.projectApproval';
    case 'home':
      return 'chat.permission.homeApproval';
    case 'agent':
      return 'chat.permission.agentApproval';
    case 'profile':
      return 'chat.permission.profileApproval';
    case 'secret':
      return onlyManaged(permission.secret) ? 'chat.permission.secretManagedApproval' : 'chat.permission.secretApproval';
    default:
      return 'chat.permission.approval';
  }
}

function onlyManaged(secret: T.ChatSecretApproval | undefined): boolean {
  if (!secret?.before || !secret.delivery || !secret.leadManaged || secret.leadManagedBefore) return false;
  const { before, delivery } = secret;
  return before.host === delivery.host && before.header === delivery.header && before.prefix === delivery.prefix && before.env === delivery.env;
}
