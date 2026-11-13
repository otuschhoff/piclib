import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import type {AIReviewFaceDTO,FaceContextDTO,FaceDTO} from './contracts';
import FaceBoxes from './FaceBoxes.svelte';
import {canInspectAIFace,faceMatchesContext,facePreviewMatches} from './faceAI';

const preview={decoder:'synthetic-fixture',orientation:6,crop:{x:0,y:0,w:1,h:1},steps:['decode','orient']};
const context:FaceContextDTO={fileId:'3',representation:'4',sourceRevision:'a'.repeat(64),width:100,height:80,basis:'upright_full',needsReview:false,offline:false,provenance:JSON.stringify(preview)};
const provenance=JSON.stringify({model:'synthetic-profile',confidence:.95,transform:{
  profile:'synthetic-profile',detector:'fixture-detector',recognizer:'fixture-recognizer',
  preview:{steps:preview.steps,crop:preview.crop,orientation:6,decoder:preview.decoder},
}});
const region:FaceDTO={id:'face-fixture',fileId:'3',representation:'4',sourceRevision:context.sourceRevision,revision:'2',
  x:.2,y:.3,w:.1,h:.2,person:'',state:'unknown',basis:'upright_full',provenance};
const suggestion:AIReviewFaceDTO={id:region.id,fileId:region.fileId,sourceRevision:region.sourceRevision,revision:region.revision,photoId:'1',person:'person-fixture',score:.8};

describe('face preview provenance and rendered boxes',()=>{
  it('distinguishes only the inspected face while keeping other matching faces visible',()=>{
    const other={...region,id:'other-face',x:.6,y:.5};
    const body=render(FaceBoxes,{props:{faces:[region,other],context,selectedID:region.id}}).body;
    expect(body.match(/<rect /g)).toHaveLength(2);
    expect(body.match(/data-selected="true"/g)).toHaveLength(1);
    expect(body.match(/stroke-width=".009"/g)).toHaveLength(1);
    expect(body.match(/stroke-dasharray=".015 .006"/g)).toHaveLength(1);
    expect(body.match(/fill="#ffd16644"/g)).toHaveLength(1);
    expect(body).toContain('aria-label="Inspected face face-fixture"');
    expect(body).toContain('aria-label="Face other-face"');
    expect(body).toContain('fill="none"');
    expect(body).toContain('stroke-width=".004"');
    expect(body).toContain('<title>Inspected face face-fixture');
  });
  it('never renders or highlights a stale selected face, but retains other current faces',()=>{
    const stale={...region,sourceRevision:'b'.repeat(64)};
    const other={...region,id:'other-face',x:.6};
    const body=render(FaceBoxes,{props:{faces:[stale,other],context,selectedID:region.id}}).body;
    expect(body.match(/<rect /g)).toHaveLength(1);
    expect(body).toContain('aria-label="Face other-face"');
    expect(body).not.toContain('face-fixture');
    expect(body).not.toContain('data-selected');
    expect(body).not.toContain('stroke-dasharray');
  });
  it('renders AI envelope boxes and permits inspecting the matching native region',()=>{
    expect(facePreviewMatches(provenance,context.provenance)).toBe(true);
    expect(faceMatchesContext(region,context)).toBe(true);
    expect(canInspectAIFace(suggestion,[region],context)).toBe(true);
    const body=render(FaceBoxes,{props:{faces:[region],context}}).body;
    expect(body).toContain('<rect');
    for(const attribute of ['x="0.2"','y="0.3"','width="0.1"','height="0.2"'])expect(body).toContain(attribute);
  });
  it('retains exact manual matching and rejects stale preview content, even with matching envelope metadata',()=>{
    expect(facePreviewMatches(context.provenance,context.provenance)).toBe(true);
    expect(faceMatchesContext({...region,provenance:context.provenance},context)).toBe(true);
    for(const stale of [{...preview,orientation:1},{...preview,crop:{...preview.crop,x:.1}},{...preview,steps:['orient','decode']},{...preview,extra:'changed'}]){
      const current={...context,provenance:JSON.stringify(stale)};
      expect(facePreviewMatches(provenance,current.provenance)).toBe(false);
      expect(canInspectAIFace(suggestion,[region],current)).toBe(false);
      expect(render(FaceBoxes,{props:{faces:[region],context:current}}).body).not.toContain('<rect');
    }
  });
  it('does not relax source revision, representation, file, coordinate basis or optimistic revision checks',()=>{
    for(const changed of [{sourceRevision:'b'.repeat(64)},{representation:'other'},{fileId:'other'},{basis:'preview'}]){
      const stale={...region,...changed};
      expect(faceMatchesContext(stale,context)).toBe(false);
      expect(canInspectAIFace(suggestion,[stale],context)).toBe(false);
      expect(render(FaceBoxes,{props:{faces:[stale],context}}).body).not.toContain('<rect');
    }
    expect(canInspectAIFace({...suggestion,revision:'older'},[region],context)).toBe(false);
    expect(canInspectAIFace({...suggestion,fileId:'other'},[region],context)).toBe(false);
    expect(canInspectAIFace(suggestion,[region],{...context,offline:true})).toBe(false);
    expect(canInspectAIFace(suggestion,[region],null)).toBe(false);
  });
  it('fails closed on malformed envelopes, missing preview data and unexpected JSON types',()=>{
    for(const malformed of ['{','null','[]','{"transform":null}','{"transform":{"preview":null}}','{"transform":{"preview":[]}}','{"transform":{"Preview":{}}}','{"preview":{}}']){
      expect(facePreviewMatches(malformed,context.provenance)).toBe(false);
      expect(facePreviewMatches(malformed,'{')).toBe(false);
    }
    expect(facePreviewMatches(provenance,'invalid')).toBe(false);
  });
});
