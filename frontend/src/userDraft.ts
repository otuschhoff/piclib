import type {PrincipalCommand,PrincipalDTO} from './contracts';

export function principalDraft(user:PrincipalDTO|null=null):PrincipalCommand {
  return {id:user?.id??'',username:user?.username??'',role:user?.role??'viewer',expectedRevision:user?.revision??'',disabled:user?.disabled??false,password:''};
}

export function rebasePrincipalDraft(draft:PrincipalCommand,current:PrincipalDTO):PrincipalCommand {
  if(!draft.id||draft.id!==current.id||current.role==='owner')throw new Error('Refresh the same non-owner user before retrying.');
  return {...draft,expectedRevision:current.revision};
}
