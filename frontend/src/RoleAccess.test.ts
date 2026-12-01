import {render} from 'svelte/server';
import {describe,expect,it} from 'vitest';
import {Client} from './api';
import LibraryBrowser from './LibraryBrowser.svelte';
import Users from './Users.svelte';
import Comments from './Comments.svelte';
import PairPanel from './PairPanel.svelte';
import PeopleView from './PeopleView.svelte';
import JobCenter from './JobCenter.svelte';
import MapServices from './MapServices.svelte';
import PhotoLibrary from './PhotoLibrary.svelte';
import {prototypeInfo} from './grid';
import {principalDraft,rebasePrincipalDraft} from './userDraft';
import type {PrincipalDTO} from './contracts';

const onfailure=()=>{};
function clientFor(role:string){const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});client.accessRole=role;return client}
function browse(role:string){return render(LibraryBrowser,{props:{client:clientFor(role),revision:1,desktop:true,onfailure,onsettings:()=>{}}}).body}

describe('named-user access surfaces',()=>{
  it('keeps host identity separate and fails closed for unknown access roles',()=>{
    const client=clientFor('viewer');
    expect(client.session.role).toBe('browser');expect(client.canEdit).toBe(false);expect(client.isOwner).toBe(false);
    client.accessRole='editor';expect(client.canEdit).toBe(true);expect(client.isOwner).toBe(false);
    client.accessRole='owner';expect(client.canEdit).toBe(true);expect(client.isOwner).toBe(true);
    client.accessRole='';expect(client.canEdit).toBe(false);expect(client.isOwner).toBe(false);
  });
  it('retains viewer browsing, album filters, comparisons and read-only previews',()=>{
    const body=browse('viewer');
    for(const text of ['Global search','data-filter-section="location"','Manage people','Map services','All photos','Open selected','Refresh exact-copy groups','Generate organization preview','Inspect selected picture'])expect(body).toContain(text);
    expect(body).not.toContain('data-library-view=');
    for(const text of ['data-create-album','Choose files for import intent','Verified imports','Private browser staging','Approve managed destination writes','Queue conditional undo','Migrations','Start / recheck similarity analysis','Group selected pictures'])expect(body).not.toContain(text);
    expect(body).toContain('data-sidebar-labels');
  });
  it('allows editor imports and organization but hides root grants, recovery and administration',()=>{
    const body=browse('editor');
    for(const text of ['data-create-album','data-sidebar-labels','Choose files for import intent','Import selected discoveries','Private browser staging','Inspect / prepare verified copy preview'])expect(body).toContain(text);
    for(const text of ['Explicit root write consent','Approve managed destination writes','Discover an unmanaged directory','directory role change or removal','Recent operations and recovery manifests','Queue conditional undo','Discard private staging','Export recovery manifest'])expect(body).not.toContain(text);
    const jobs=render(JobCenter,{props:{client:clientFor('editor'),revision:1,desktop:true,onfailure}}).body;
    expect(jobs).not.toContain('Authorize directory');expect(jobs).toContain('Verify explicit files');
  });
  it('keeps comments, pair viewing, people filters and maps available without viewer mutations',()=>{
    const client=clientFor('viewer');
    const comments=render(Comments,{props:{client,photo:'1',photoRevision:'1',onfailure}}).body;
    expect(comments).toContain('Refresh comments');expect(comments).toContain('Export comments JSON');expect(comments).not.toContain('Save comment');
    expect(render(PairPanel,{props:{client,photo:'1',revision:1,candidates:[],onopen:()=>{},onfailure}}).body).not.toContain('Explicit manual pairing');
    const people=render(PeopleView,{props:{client,revision:1,selected:[],photo:undefined,onfilter:()=>{},onchanged:()=>{},onfailure}}).body;
    expect(people).toContain('All people');expect(people).not.toContain('Create person');expect(people).not.toContain('Local face AI');
    const maps=render(MapServices,{props:{client,photo:undefined,ontiles:()=>{},onchanged:()=>{},onfailure}}).body;
    expect(maps).toContain('Preview configured world tiles');expect(maps).not.toContain('Save map provider settings');expect(maps).not.toContain('Request selected coordinates');
  });
  it('shows owner user settings only and enforces password/username form constraints',()=>{
    for(const role of ['editor','viewer'])expect(render(Users,{props:{client:clientFor(role),onfailure}}).body).not.toContain('Save user');
    const body=render(Users,{props:{client:clientFor('owner'),onfailure}}).body;
    for(const text of ['People with access','One fixed owner','Albums are shared','Disabled (uncheck to enable)','Initial password','minlength="12"','maxlength="64"','value="editor"','value="viewer"'])expect(body).toContain(text);
    expect(body).not.toContain('value="owner"');
  });
  it('also hides fixture mutation controls for explicitly read-only prototype sessions',()=>{
    const initial=prototypeInfo({enabled:true,count:10,album:0,selection:0,progress:0,intent:'',smoke:false});
    const body=render(PhotoLibrary,{props:{role:'browser',csrf:'fixture',revision:1,initial,canEdit:false}}).body;
    expect(body).toContain('Review album');expect(body).toContain('Global search');
    expect(body).not.toContain('Choose files (Alt+O)');expect(body).not.toContain('Add selected to Review album');
  });
});

describe('revision-safe user drafts',()=>{
  const user:PrincipalDTO={id:'2',username:'alice',role:'viewer',revision:'7',disabled:false};
  it('creates users without an id/revision and leaves existing passwords unchanged by default',()=>{
    expect(principalDraft()).toEqual({id:'',expectedRevision:'',username:'',role:'viewer',disabled:false,password:''});
    expect(principalDraft(user)).toEqual({id:'2',expectedRevision:'7',username:'alice',role:'viewer',disabled:false,password:''});
  });
  it('rebases only after explicit comparison while preserving proposed access and password',()=>{
    const draft={...principalDraft(user),username:'alice.new',role:'editor',disabled:true,password:'long replacement password'};
    const current={...user,revision:'8',username:'alice.current'};
    const result=rebasePrincipalDraft(draft,current);
    expect(result).toEqual({...draft,expectedRevision:'8'});
    expect(draft.expectedRevision).toBe('7');
    expect(result.password).toBe(draft.password);
    expect(()=>rebasePrincipalDraft(draft,{...current,id:'3'})).toThrow();
    expect(()=>rebasePrincipalDraft(draft,{...current,role:'owner'})).toThrow();
    expect(()=>rebasePrincipalDraft(principalDraft(),current)).toThrow();
  });
});
