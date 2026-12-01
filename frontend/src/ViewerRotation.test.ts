import {render} from 'svelte/server';
import {describe,expect,it} from 'vitest';
import {Client} from './api';
import ViewerRotation from './ViewerRotation.svelte';

describe('saved viewer rotation',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  it('separates catalog rotation from a small explicitly approved original-file commit',()=>{
    const body=render(ViewerRotation,{props:{client,file:'1',sourceRevision:'source',photoRevision:'1',ready:true,onchanged:()=>{},onfailure:()=>{}}}).body;
    expect(body).toContain('aria-label="Rotate left"');
    expect(body).toContain('aria-label="Rotate right"');
    for(const direction of ['left','right']){
      const button=body.match(new RegExp(`<button\\b[^>]*data-viewer-rotate="${direction}"[^>]*>[\\s\\S]*?</button>`))?.[0]??'';
      expect(button).toContain('icon-button');
      expect(button).toContain(`data-icon="rotate${direction==='left'?'Left':'Right'}"`);
      expect(button).toContain('save in catalog only');
      expect(button).toContain('aria-hidden="true"');
    }
    expect(body).toContain('data-viewer-commit-rotation');
    expect(body).toContain('aria-label="Save rotation to file"');
    expect(body).not.toContain('Commit orientation to file');
    expect(body.match(/<button[^>]*disabled[^>]*>/g)).toHaveLength(3);
  });
  it('protects existing inspector drafts',()=>{
    const body=render(ViewerRotation,{props:{client,file:'1',sourceRevision:'source',photoRevision:'1',ready:true,disabled:true,onchanged:()=>{},onfailure:()=>{}}}).body;
    expect(body).toContain('Save or discard inspector drafts before rotating.');
  });
});
