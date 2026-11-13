import type {AICommand, AIQueueCommand, AIReviewFaceDTO, AIStatusDTO, BrowseItem, FaceCommand, FaceContextDTO, FaceDTO} from './contracts';

function isRecord(value:unknown):value is Record<string,unknown> {
  return typeof value==='object'&&value!==null&&!Array.isArray(value);
}

function sameJSON(left:unknown,right:unknown):boolean {
  if(left===right)return true;
  if(Array.isArray(left)&&Array.isArray(right))return left.length===right.length&&left.every((value,index)=>sameJSON(value,right[index]));
  if(!isRecord(left)||!isRecord(right))return false;
  const keys=Object.keys(left);
  return keys.length===Object.keys(right).length&&keys.every(key=>Object.hasOwn(right,key)&&sameJSON(left[key],right[key]));
}

export function facePreviewMatches(provenance:string,currentPreview:string):boolean {
  try{
    const saved:unknown=JSON.parse(provenance),current:unknown=JSON.parse(currentPreview);
    if(!isRecord(saved)||!isRecord(current))return false;
    if(provenance===currentPreview)return true;
    if(!isRecord(saved.transform)||!isRecord(saved.transform.preview))return false;
    return sameJSON(saved.transform.preview,current);
  }catch{return false}
}

export function faceMatchesContext(face:FaceDTO,context:FaceContextDTO|null):boolean {
  return !!context&&face.fileId===context.fileId&&face.representation===context.representation&&
    face.sourceRevision===context.sourceRevision&&face.basis===context.basis&&facePreviewMatches(face.provenance,context.provenance);
}

export function canInspectAIFace(face:AIReviewFaceDTO,faces:FaceDTO[],context:FaceContextDTO|null):boolean {
  return !!context&&!context.offline&&context.fileId===face.fileId&&context.sourceRevision===face.sourceRevision&&
    faces.some(region=>region.id===face.id&&region.revision===face.revision&&faceMatchesContext(region,context));
}

export function selectedAIFiles(selected: Pick<BrowseItem, 'fileId'>[]): string[] {
  return [...new Set(selected.map(photo => photo.fileId).filter(Boolean))];
}

export function aiQueueCommand(files: string[], requestId: string): AIQueueCommand {
  if (!files.length || files.length > 200) throw Error('Select between 1 and 200 source files.');
  return {requestId, files:[...files]};
}

export function aiSettingsCommand(status: AIStatusDTO, action: string, enabled: boolean, recognition: boolean, {
  downloadConsent=false, detectionConsent=false, biometricConsent=false, downloadRecognition=false, destructiveConsent=false,
}: {
  downloadConsent?:boolean; detectionConsent?:boolean; biometricConsent?:boolean; downloadRecognition?:boolean; destructiveConsent?:boolean;
} = {}): AICommand {
  if (action === 'download' && !downloadConsent) throw Error('Explicit license and download consent is required.');
  if (action === 'configure' && enabled && !detectionConsent) throw Error('Explicit subject-processing consent for detection is required.');
  if (action === 'configure' && recognition && (!enabled || !biometricConsent)) throw Error('Recognition requires enabled detection and explicit biometric consent.');
  if (aiEraseWarnings[action] && !destructiveConsent) throw Error('Explicit confirmation of this destructive action is required.');
  return {
    action, expectedRevision: status.revision,
    enabled: action === 'configure' && enabled,
    recognition: action === 'download' ? downloadRecognition : action === 'configure' && enabled && recognition,
    consent: action === 'download' ? downloadConsent : action === 'configure' ? enabled && detectionConsent : !!aiEraseWarnings[action] && destructiveConsent,
  };
}

export function aiFaceState(face: AIReviewFaceDTO, state: 'confirmed' | 'ignored' | 'not_face'): FaceCommand {
  if (state === 'confirmed' && !face.person) throw Error('No suggested identity to confirm; use the manual people editor.');
  return {action:'state', id:face.id, fileId:face.fileId, sourceRevision:face.sourceRevision,
    expectedRevision:face.revision, person:state === 'confirmed' ? face.person : '', state,
    x:null, y:null, w:null, h:null};
}

export const aiEraseWarnings: Record<string, string> = {
  'erase-embeddings': 'Erase encrypted embeddings and disable AI? Native people, face annotations and their history are retained. Photos are never deleted.',
  'erase-all': 'Delete ALL native people, faces and people history, including manually created annotations, and disable AI? This cannot be undone. Photos are never deleted.',
  'remove-models': 'Remove downloaded models and disable AI? Encrypted embeddings and native annotations are retained. Photos are never deleted.',
};
