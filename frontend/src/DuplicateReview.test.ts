import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import DuplicateReview from './DuplicateReview.svelte';
import {parseMinMiBToBytes} from './format';
import {parseExactPage,parseBatchCleanupPreviewDTO,parseCloneDedupeDTO,parseSimilarityJobDTO,parseSimilarityClustersDTO} from './contracts';
describe('duplicate review safeguards',()=>{
  it('distinguishes content, representations and versions without automatic removal',()=>{
    const body=render(DuplicateReview,{props:{client:new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure:()=>{},onchanged:()=>{}}}).body;
    for(const text of ['Exact content copies','full SHA-256','RAW/JPEG','not removal permission','Refresh exact-copy groups','Start / recheck similarity analysis','permission to remove anything','not global score order','Largest space savings','Managed actionable only'])expect(body).toContain(text);
    expect(body).not.toContain('Delete all duplicates');
    const viewer=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    viewer.setCapabilities({accessRole:'viewer',principalId:'v1'});
    const viewerBody=render(DuplicateReview,{props:{client:viewer,onfailure:()=>{},onchanged:()=>{}}}).body;
    expect(viewerBody).not.toContain('data-batch-cleanup-planner');
  });
  it('validates string revisions and bounded typed group results',()=>{
    const page=parseExactPage({
      revision:'9223372036854775807',
      summary:{totalGroups:1,totalExtraCopies:2,totalReclaimableBytes:'17179869184',actionableManagedBytes:'8589934592'},
      groups:[{sha256:'a'.repeat(64),bytes:'8589934592',copies:3,reclaimableBytes:'17179869184',managedCopies:2,actionableCopies:1}],
      members:[],
      more:false
    });
    expect(page.groups[0]?.bytes).toBe('8589934592');
    expect(page.groups[0]?.reclaimableBytes).toBe('17179869184');
    expect(page.summary.actionableManagedBytes).toBe('8589934592');
    expect(()=>parseExactPage({revision:2,groups:[],members:[],more:false})).toThrow();
    const preview=parseBatchCleanupPreviewDTO({
      revision:'42',
      items:[{sha256:'b'.repeat(64),bytes:'4096',keeper:'1',keeperPath:'Archive/a.jpg',keeperRootName:'Main',keeperRevision:'rev-k',remove:'2',removePath:'Inbox/a.jpg',removeRootName:'Main',removeRevision:'rev-r',consolidationSummary:'+2 tags, +1 album'}],
      skipped:[{sha256:'c'.repeat(64),fileId:'3',path:'Old/c.jpg',rootName:'ReadOnly',reason:'unmanaged_root',detail:'Unmanaged copies are read-only'}],
      totalGroupsExamined:2,
      totalReclaimableBytes:'4096',
      truncated:false
    });
    expect(preview.items).toHaveLength(1);
    expect(preview.items[0]?.consolidationSummary).toBe('+2 tags, +1 album');
    expect(preview.skipped[0]?.reason).toBe('unmanaged_root');
    const simJob=parseSimilarityJobDTO({running:false,state:'completed',total:10,attempted:10,stored:10,clusters:2,failures:0,lastFailure:'',error:'',recipe:'v2'});
    expect(simJob.clusters).toBe(2);
    const simClusters=parseSimilarityClustersDTO({
      revision:'9',
      recipe:'v2',
      total:1,
      more:false,
      summary:{totalClusters:1,resizedClusters:1,nearIdenticalClusters:0,totalReclaimableBytes:'2048',actionableManagedClusters:1,actionableManagedBytes:'2048'},
      clusters:[{
        clusterId:'1',
        kind:'resized_recompressed',
        memberCount:2,
        maxPixels:'120000',
        reclaimableBytes:'2048',
        members:[{
          fileId:'10',photoId:'1',versionId:'1',version:1,format:'jpeg',role:'original',path:'2024/high.jpg',
          rootId:'3',rootName:'Piclib',rootKind:'managed',bytes:'4096',width:4000,height:3000,pixelArea:'12000000',
          isHighestRes:true,sourceRevision:'rev-a',candidateRevision:'cand-a',captureDate:'2024-06-01T12:00:00Z',
          description:'Beach Sunset',
          tagCount:2,albumCount:1,commentCount:0,hasLocation:true,hasDescription:true,
          hashDistance:1,pixelDistance:0.008,matchPercent:99
        }]
      }]
    });
    expect(simClusters.clusters[0]?.kind).toBe('resized_recompressed');
    expect(simClusters.summary.actionableManagedClusters).toBe(1);
    expect(simClusters.clusters[0]?.members[0]?.tagCount).toBe(2);
    expect(simClusters.clusters[0]?.members[0]?.matchPercent).toBe(99);
    const cloneRes=parseCloneDedupeDTO({id:'11111111-1111-4111-8111-111111111111',clonedCount:2,failedCount:0,reclaimedBytes:'8192',items:[{keeperId:'1',targetId:'2',path:'Inbox/a.jpg',bytes:'4096',status:'cloned',error:''}]});
    expect(cloneRes.clonedCount).toBe(2);
    expect(parseMinMiBToBytes(null)).toBe('');
    expect(parseMinMiBToBytes(undefined)).toBe('');
    expect(parseMinMiBToBytes('')).toBe('');
    expect(parseMinMiBToBytes(0)).toBe('');
    expect(parseMinMiBToBytes(2.5)).toBe(String(Math.floor(2.5*1024*1024)));
    expect(parseMinMiBToBytes(' 1.5 ')).toBe(String(Math.floor(1.5*1024*1024)));
  });
  it('starts with exact copies, renders owner batch planner, and retains separate similarity and version entry points',()=>{
    const body=render(DuplicateReview,{props:{client:new Client({role:'desktop',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure:()=>{},onchanged:()=>{}}}).body;
    expect(body).toContain('data-review-mode="exact" aria-pressed="true"');
    expect(body).toContain('data-review-mode="similar" aria-pressed="false"');
    expect(body).toContain('data-review-mode="versions"');
    expect(body).toContain('data-batch-cleanup-planner');
    expect(body).toContain('Automatically copy missing metadata, tags, and album memberships');
    expect(body).toContain('Preview batch retirement plan');
    expect(body).toContain('Run background similarity scan');
    expect(body).toContain('data-similarity-clusters');
    expect(body).toContain('data-triage-mode="focus"');
    expect(body).toContain('Resized / re-encoded');
    expect(body).toContain('data-exact-fullscreen-dialog');
    expect(body).toContain('data-similarity-fullscreen-dialog');
    expect(body).toContain('data-similarity-open-fullscreen');
    expect(body).toContain('Open File recovery');
    expect(body).not.toContain('No exact-copy groups on this catalog page');
  });
});
