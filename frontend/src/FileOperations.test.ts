import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import FileOperations from './FileOperations.svelte';
import {parseRecoveryItemsDTO,parseRecoveryPurgeDTO} from './contracts';

describe('guided individual copy intake',()=>{
  function body(role:string){
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    client.accessRole=role;
    return render(FileOperations,{props:{client,onfailure:()=>{}}}).body;
  }
  it('separates local staging, source/destination inspection and approval',()=>{
    const html=body('owner');
    for(const text of ['1. Choose a local file','2. Inspect file','Inspect only','explicit duplicate/version decision','keep the upload/resume ID','data-write-consent','data-import-recovery','data-recovery-purge','Inspect recovery items to reclaim space'])expect(html).toContain(text);
    expect(html).not.toContain('Exact-match file ID (reuse only)');
    expect(html).not.toContain('Existing photo ID (add-as-version only)');
    expect(html).not.toContain('Approve verified import copy</button>');
    expect(html).not.toContain('Pause after current upload chunk</button>');
  });
  it('keeps editor staging/copy and actor-scoped jobs without owner consent/recovery',()=>{
    const html=body('editor');
    expect(html).toContain('Photo to stage');
    expect(html).toContain('permission-scoped cancellation/retry');
    for(const text of ['data-write-consent','data-import-recovery','data-recovery-purge','Discard private staging','Export recovery manifest'])expect(html).not.toContain(text);
  });
  it('validates typed recovery items and purge outcome contracts',()=>{
    const list=parseRecoveryItemsDTO({
      summary:{trackedBytes:'4096',eligibleBytes:'4096',purgedBytes:'0',stagingReservedBytes:'0',stagingCommittedBytes:'0'},
      items:[{operationId:'11111111-1111-4111-8111-111111111111',ordinal:1,operationMode:'exact-cleanup',isDuplicateCleanup:true,rootId:'1',rootName:'Main',recoveryPath:'.piclib-recovery/x/a.jpg',originalPath:'Inbox/a.jpg',sha256:'a'.repeat(64),bytes:'4096',recoveredAt:'1700000000',ageDays:45,eligible30d:true,liveKeeperCount:1}]
    });
    expect(list.items[0]?.eligible30d).toBe(true);
    const purge=parseRecoveryPurgeDTO({
      id:'22222222-2222-4222-8222-222222222222',
      mode:'unlink',
      purgedCount:1,
      failedCount:0,
      reclaimedBytes:'4096',
      items:[{operationId:'11111111-1111-4111-8111-111111111111',ordinal:1,path:'Inbox/a.jpg',bytes:'4096',status:'purged',error:''}]
    });
    expect(purge.reclaimedBytes).toBe('4096');
  });
});
