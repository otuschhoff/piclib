import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import LibraryBrowser from './LibraryBrowser.svelte';
import PairPanel from './PairPanel.svelte';
import MetadataEditor from './MetadataEditor.svelte';
import OrganizationPreview from './OrganizationPreview.svelte';
describe('photo-first production browsing',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  it('exposes global catalog actions only to editors and waits for a version before enabling them',()=>{
    const renderFor=(role:string)=>{
      const active=new Client(client.session);
      active.accessRole=role;
      return render(LibraryBrowser,{props:{client:active,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}}).body;
    };
    const editor=renderFor('editor');
    expect(editor).toMatch(/<button(?=[^>]+data-catalog-change="undo")(?=[^>]+\bdisabled\b)[^>]+>/);
    expect(editor).toMatch(/<button(?=[^>]+data-catalog-change="redo")(?=[^>]+\bdisabled\b)[^>]+>/);
    expect(renderFor('viewer')).not.toContain('data-catalog-change=');
  });
  it('offers one photo grid with combinable filters instead of separate browsing modes',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    for(const text of ['Global search','Filename','Date taken','Open selected','About browser upload','Name','Source folders','Storage','Folder / area','Directory / subfolder','More matching options','Clear all filters','Show photos'])expect(body).toContain(text);
    expect(body).toContain('data-storage-filter');
    expect(body).toContain('data-source-filter');
    expect(body).toContain('data-dir-filter');
    expect(body).toContain('role="grid"');expect(body).not.toContain('Choose files for import intent');
    expect(body).toContain('managed-file writes require separate review and approval');
    expect(body).not.toContain('Reference-only library');
    expect(body).not.toContain('data-library-view=');
    expect(body).not.toContain('class="library-views"');
    expect(body).toContain('Results update as you choose');
    expect(body).toContain('data-filter-section="dates"');
    expect(body).not.toContain('Apply dates');
    expect(body).toContain('filter-drawer-footer');
    expect(body.indexOf('id="photo-library-grid"')).toBeLessThan(body.indexOf('data-tool-section="sources"'));
    expect(body).toMatch(/class="workflow-sheet"[^>]*hidden/);
    expect(body).toMatch(/class="browse-filters"[^>]*hidden/);
  });
  it('defaults to Date taken and Newest without a timezone suffix',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    const sort=body.match(/<label>Sort<select\b[\s\S]*?<\/select>/)?.[0]??'';
    const order=body.match(/<label>Order<select\b[\s\S]*?<\/select>/)?.[0]??'';
    expect(sort).toMatch(/<option\b(?=[^>]*value="date")(?=[^>]*\bselected\b)[^>]*>Date taken<\/option>/);
    expect(sort).not.toContain('UTC');
    expect(order).toMatch(/<option\b(?=[^>]*value="desc")(?=[^>]*\bselected\b)[^>]*>Newest<\/option>/);
  });
  it('uses labeled symbols for familiar toolbar actions and keeps management tools',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    for(const label of ['Settings','Refresh photos','Close filters','Close tools']){
      const button=body.match(new RegExp(`<button\\b[^>]*aria-label="${label}"[^>]*>[\\s\\S]*?</button>`))?.[0]??'';
      expect(button).toContain(`title="${label}"`);
      expect(button).toContain('aria-hidden="true"');
      expect(button).toContain('focusable="false"');
    }
    expect(body).toContain('Manage people');
    expect(body).toContain('Map services');
    expect(body).toContain('Compare versions');
    expect(body).toContain('Album organization');
    const add=body.match(/<button\b[^>]*data-add-photos[^>]*>[\s\S]*?<\/button>/)?.[0]??'';
    expect(add).toContain('data-icon="add"');
    expect(add).toContain('Add photos</button>');
    expect(add).not.toContain('+ Add photos');
  });
  it('offers compact label order buttons with name selected by default',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    expect(body).toMatch(/<button[^>]+aria-label="Sort labels by name \(A–Z\)"[^>]+aria-pressed="true"[^>]*>A–Z<\/button>/);
    expect(body).toMatch(/<button[^>]+aria-label="Sort labels by photo count"[^>]+aria-pressed="false"[^>]*>Count<\/button>/);
    expect(body).not.toContain('Choose labels to filter photos.');
  });
  it('presents the four sidebar sections in order with accessible size controls',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    expect([...body.matchAll(/data-sidebar-section="([^"]+)"/g)].map(match=>match[1])).toEqual(['albums','labels','places','people']);
    expect(body).not.toContain('About albums');
    for(const label of ['Albums','Labels']){
      expect(body).toMatch(new RegExp(`role="separator"[^>]+aria-label="Resize ${label} section"[^>]+aria-orientation="horizontal"`));
    }
    expect(body).toMatch(/role="separator"[^>]+aria-label="Resize library sidebar"[^>]+aria-orientation="vertical"/);
  });
  it('leaves Fit photos unchecked by default',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    const checkbox=body.match(/<input\b[^>]*>\s*Fit photos/)?.[0];
    expect(checkbox).toBeDefined();
    expect(checkbox).not.toMatch(/\bchecked\b/);
  });
  it('offers a native-only non-executing file intent',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:true,onfailure:()=>{},onsettings:()=>{}}});
    expect(body).toContain('Choose files for import intent');expect(body).not.toContain('About browser upload');
  });
  it('keeps task models mounted but presents only the chosen workflow',()=>{
    const body=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}}).body;
    for(const task of ['tags','organize','duplicates','advanced','help'])expect(body).toMatch(new RegExp(`data-tool-section="${task}" hidden`));
    expect(body).toContain('data-open-activity');
    expect(body).toContain('>Sources</span></button>');
    expect(body).toContain('More tools');
    expect(body).toContain('Other tasks');
    expect(body).not.toContain('Tag selected photos</button>');
    expect(body).toContain('Opening this panel never starts');
    expect(body).toContain('Apple library schemas');
  });
  it('explains independent pair identities and revision-guarded manual association',()=>{
    const {body}=render(PairPanel,{props:{client,photo:'1',revision:1,candidates:[],onopen:()=>{},onfailure:()=>{}}});
    expect(body).toContain('Expand RAW/JPEG pair');
    expect(body).toContain('not merged identities or versions');
    expect(body).toContain('expected file revision');
    expect(body).not.toContain('Delete original');
  });
  it('exposes catalog-only metadata and a preview-only organization surface',()=>{
    const metadata=render(MetadataEditor,{props:{client,photo:'1',onfailure:()=>{}}}).body;
    expect(metadata).toContain('Catalog metadata editor and provenance');expect(metadata).toContain('sidecars are never written');
    const preview=render(OrganizationPreview,{props:{client,photos:['1'],onfailure:()=>{}}}).body;
    expect(preview).toContain('explicit approval');expect(preview).toContain('100 photos / 500 files');
    expect(preview).toContain('Generate organization preview');expect(preview).not.toContain('>Apply<');
  });
});
