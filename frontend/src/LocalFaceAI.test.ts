import {render} from 'svelte/server';
import {describe,it,expect,vi} from 'vitest';
import {Client} from './api';
import {LibraryClient,parseAIStatusDTO,parseAIReviewDTO,type AIStatusDTO,type AIReviewFaceDTO} from './contracts';
import LocalFaceAI from './LocalFaceAI.svelte';
import PeopleView from './PeopleView.svelte';
import {aiEraseWarnings,aiFaceState,aiQueueCommand,aiSettingsCommand,selectedAIFiles} from './faceAI';

const status:AIStatusDTO={enabled:false,recognition:false,revision:'9007199254740993',profile:'local-cpu',ready:true,problem:'',analyses:0,faces:0,embeddings:0};
const face:AIReviewFaceDTO={id:'face-1',photoId:'2',fileId:'3',sourceRevision:'a'.repeat(64),revision:'7',person:'person-1',score:.8};

describe('optional local face AI',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  const callbacks={oninspect:async()=>true,onchanged:()=>{},onfailure:()=>{}};
  it('keeps license download, detection and biometric consent separate and initially unchecked',()=>{
    const body=render(LocalFaceAI,{props:{client,...callbacks}}).body;
    for(const text of ['Disabled by default','Manual people remains usable','macOS ARM64','Downloading does not enable','YuNet (MIT)','SFace (Apache 2.0)','ONNX Runtime (MIT)','third-party notices','explicitly consent to biometric recognition','maximum 200','Job center','cancel and retry','never automatic assignments','0/2550','0.08','not population guarantees','SQLite backup'])expect(body).toContain(text);
    expect(body).not.toContain('checked');
    expect(body).not.toContain('<img');
    expect(body).toMatch(/disabled[^>]*>Analyze selected files/);
    expect(body).toContain('AI status unavailable. Manual annotations are still available.');
    expect(body).toContain('Include SFace recognizer assets in this download (does not enable recognition)');
    expect(body).toContain('explicitly consent to processing these subjects for local face detection');
    expect(body).toContain('Downloads finish within this HTTP request, not in Job center');
    expect(body).toContain('cancel and retry apply only to analysis jobs');
  });
  it('integrates into the manual editor without removing regions or undo',()=>{
    const body=render(PeopleView,{props:{client,photo:undefined,onfilter:()=>{},onchanged:()=>{},onfailure:()=>{}}}).body;
    for(const text of ['Optional local face AI','Selected picture regions','Recent reversible people changes','Create person','Select a picture'])expect(body).toContain(text);
  });
  it('requires independent consent and uses the exact status revision for guarded writes',()=>{
    expect(()=>aiSettingsCommand(status,'download',false,false)).toThrow('download consent');
    expect(aiSettingsCommand(status,'download',true,true,{downloadConsent:true})).toEqual({action:'download',expectedRevision:status.revision,enabled:false,recognition:false,consent:true});
    expect(()=>aiSettingsCommand(status,'configure',true,false)).toThrow('subject-processing consent');
    expect(()=>aiSettingsCommand({...status,enabled:true},'configure',true,false)).toThrow('subject-processing consent');
    expect(()=>aiSettingsCommand(status,'configure',true,false,{downloadConsent:true,biometricConsent:true})).toThrow('subject-processing consent');
    expect(aiSettingsCommand(status,'configure',true,false,{detectionConsent:true})).toMatchObject({enabled:true,recognition:false,consent:true});
    expect(()=>aiSettingsCommand(status,'configure',true,true,{detectionConsent:true})).toThrow('biometric consent');
    expect(()=>aiSettingsCommand(status,'configure',false,true,{detectionConsent:true,biometricConsent:true})).toThrow();
    expect(aiSettingsCommand(status,'configure',true,true,{detectionConsent:true,biometricConsent:true})).toMatchObject({enabled:true,recognition:true,consent:true});
    expect(aiSettingsCommand({...status,enabled:true,recognition:true},'configure',false,false)).toMatchObject({enabled:false,recognition:false,consent:false});
  });
  it('selects recognizer downloads independently from enablement and biometric consent',()=>{
    expect(aiSettingsCommand(status,'download',false,false,{downloadConsent:true,downloadRecognition:true})).toEqual({
      action:'download',expectedRevision:status.revision,enabled:false,recognition:true,consent:true,
    });
    expect(aiSettingsCommand(status,'download',true,true,{downloadConsent:true,downloadRecognition:false})).toMatchObject({enabled:false,recognition:false,consent:true});
    expect(()=>aiSettingsCommand(status,'download',false,false,{downloadRecognition:true,biometricConsent:true})).toThrow('download consent');
  });
  it('limits analysis to unique explicitly selected source files, without expanding representations',()=>{
    expect(selectedAIFiles([{fileId:'3'},{fileId:'3'},{fileId:'4'}])).toEqual(['3','4']);
    expect(selectedAIFiles([])).toEqual([]);
    expect(()=>aiQueueCommand([],crypto.randomUUID())).toThrow('1 and 200');
    expect(()=>aiQueueCommand(Array.from({length:201},(_,i)=>String(i)),crypto.randomUUID())).toThrow('1 and 200');
    const files=Array.from({length:200},(_,i)=>String(i)),requestId=crypto.randomUUID();
    const command=aiQueueCommand(files,requestId);
    expect(command).toEqual({requestId,files});
    expect(command.files).not.toBe(files);
    const body=render(LocalFaceAI,{props:{client,...callbacks,selected:[]}}).body;
    expect(body).toContain('0 selected source files');
    expect(body).toContain('does not expand to other representations');
  });
  it('confirms native state with optimistic revisions, never replacing region geometry',()=>{
    expect(aiFaceState(face,'confirmed')).toEqual({action:'state',id:face.id,fileId:face.fileId,sourceRevision:face.sourceRevision,expectedRevision:'7',person:'person-1',state:'confirmed',x:null,y:null,w:null,h:null});
    for(const state of ['ignored','not_face'] as const)expect(aiFaceState(face,state)).toMatchObject({person:'',state,x:null,y:null,w:null,h:null});
    expect(()=>aiFaceState({...face,person:''},'confirmed')).toThrow('manual people editor');
  });
  it('makes all destructive scopes and deletion limitations explicit',()=>{
    expect(aiEraseWarnings['erase-embeddings']).toContain('history are retained');
    expect(aiEraseWarnings['erase-all']).toContain('including manually created');
    expect(aiEraseWarnings['erase-all']).toContain('cannot be undone');
    expect(aiEraseWarnings['remove-models']).toContain('embeddings and native annotations are retained');
    for(const action of Object.keys(aiEraseWarnings)){
      expect(()=>aiSettingsCommand(status,action,true,true)).toThrow('confirmation');
      expect(()=>aiSettingsCommand(status,action,true,true,{downloadConsent:true,detectionConsent:true,biometricConsent:true})).toThrow('confirmation');
      expect(aiSettingsCommand(status,action,true,true,{destructiveConsent:true})).toMatchObject({enabled:false,recognition:false,consent:true});
    }
    const body=render(LocalFaceAI,{props:{client,...callbacks}}).body;
    for(const text of ['Backups, key copies, WAL and SSD','cannot guarantee forensic deletion','never photos','Remove models','Erase ALL people, faces and history'])expect(body).toContain(text);
  });
  it('uses the typed AI routes, cursor and native confirmation API without embedding data',async()=>{
    const transport=vi.fn(async(path:string)=>{
      if(path==='ai/status'||path==='ai/settings')return status;
      if(path==='ai/queue')return {jobs:[],nextBefore:''};
      if(path.startsWith('ai/review'))return {faces:[face],clusters:[{faces:[face.id]}],more:false,nextAfter:'',galleryLimited:true};
      return {historyId:'change-1'};
    });
    const api=new LibraryClient(transport);
    expect(await api.aiStatus()).toEqual(status);
    const command=aiSettingsCommand(status,'configure',true,false,{detectionConsent:true});
    await api.aiSettings(command);
    expect(transport).toHaveBeenLastCalledWith('ai/settings','POST',command);
    const queue={requestId:crypto.randomUUID(),files:['3']};
    await api.aiQueue(queue);
    expect(transport).toHaveBeenLastCalledWith('ai/queue','POST',queue);
    const review=await api.aiReview('face / 1');
    expect(transport).toHaveBeenLastCalledWith('ai/review?after=face%20%2F%201');
    expect(review.faces[0]).toEqual(face);
    expect(review.galleryLimited).toBe(true);
    expect(JSON.stringify(review)).not.toContain('embedding');
    const confirmation=aiFaceState(face,'confirmed');
    expect(await api.saveFace(confirmation)).toEqual({historyId:'change-1'});
    expect(transport).toHaveBeenLastCalledWith('people/face','POST',confirmation);
    expect(parseAIStatusDTO(status).revision).toBe(status.revision);
    expect(()=>parseAIReviewDTO({...review,faces:[{...face,score:NaN}]})).toThrow();
  });
});
