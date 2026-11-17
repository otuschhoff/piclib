import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import type {Component} from 'svelte';
import {Client} from './api';
import type {BrowseItem} from './contracts';
import LibraryBrowser from './LibraryBrowser.svelte';
import Comments from './Comments.svelte';
import MetadataEditor from './MetadataEditor.svelte';
import Versions from './Versions.svelte';
import PairPanel from './PairPanel.svelte';
import PeopleView from './PeopleView.svelte';
import ViewNavigator from './ViewNavigator.svelte';
import MapServices from './MapServices.svelte';
import JobCenter from './JobCenter.svelte';

const lifecycle=vi.hoisted(()=>({mounts:[] as (()=>unknown)[]}));
vi.mock('svelte',async importOriginal=>{
  const actual=await importOriginal<typeof import('svelte')>();
  return {...actual,onMount:(callback:()=>unknown)=>{lifecycle.mounts.push(callback)}};
});

const requests:string[]=[];
const cleanups:(()=>void)[]=[];
const onfailure=vi.fn();
const photo={id:'1',fileId:'2',sourceRevision:'3'} as BrowseItem;
function mount(component:Component<any>,props:Record<string,unknown>){
  const body=render(component,{props}).body;
  for(const callback of lifecycle.mounts.splice(0)){
    const cleanup=callback();
    if(typeof cleanup==='function')cleanups.push(cleanup as ()=>void);
  }
  return body;
}
function clientFor(role:string){const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});client.accessRole=role;return client}

beforeEach(()=>{
  vi.useFakeTimers();requests.length=0;onfailure.mockClear();
  vi.stubGlobal('fetch',vi.fn((input:RequestInfo|URL,init?:RequestInit)=>{
    requests.push(`${init?.method??'GET'} ${String(input).replace('/api/v1/','').split('?')[0]}`);
    // Keep requests pending: these tests exercise real mount callbacks and route
    // selection, not generated response parsers or a simulated DOM.
    return new Promise<Response>(()=>{});
  }));
  vi.stubGlobal('ResizeObserver',class {observe(){} disconnect(){}});
  vi.stubGlobal('localStorage',{getItem:()=>null});
});
afterEach(()=>{
  for(const cleanup of cleanups.splice(0).reverse())cleanup();
  lifecycle.mounts.length=0;vi.clearAllTimers();vi.useRealTimers();vi.unstubAllGlobals();
});

describe('mounted non-owner browsing reads',()=>{
  it('reports an actual browse timeout instead of WebKit fetch-abort wording',async()=>{
    vi.mocked(fetch).mockImplementation((input,init)=>{
      if(String(input).startsWith('/api/v1/library/browse?')){
        return new Promise<Response>((_resolve,reject)=>{
          init?.signal?.addEventListener('abort',()=>reject(new DOMException('Fetch is aborted','AbortError')),{once:true});
        });
      }
      return new Promise<Response>(()=>{});
    });
    mount(LibraryBrowser,{client:clientFor('viewer'),revision:1,desktop:true,onfailure,onsettings:()=>{}});
    await vi.advanceTimersByTimeAsync(15001);
    expect(onfailure).toHaveBeenCalledOnce();
    expect(onfailure.mock.calls[0]?.[0]).toBeInstanceOf(Error);
    expect(onfailure.mock.calls[0]?.[0].message).toBe('Library request timed out');
  });
  for(const role of ['viewer','editor'])it(`${role} mount callbacks start only authorized browsing reads`,async()=>{
    const client=clientFor(role);
    const body=mount(LibraryBrowser,{client,revision:1,desktop:false,onfailure,onsettings:()=>{}});
    for(const text of ['Optional local face AI','Portable migration','File operation recovery','Save map provider settings','metadata synchronization'])expect(body).not.toContain(text);
    mount(Comments,{client,photo:'1',onfailure});
    mount(MetadataEditor,{client,photo:'1',onfailure});
    mount(Versions,{client,photo:'1',onfailure});
    mount(PairPanel,{client,photo:'1',revision:1,candidates:[],onopen:()=>{},onfailure});
    const people=mount(PeopleView,{client,photo,selected:[photo],revision:1,onfilter:()=>{},onchanged:()=>{},onfailure});
    expect(people).not.toContain('Local face AI');
    mount(ViewNavigator,{client,view:'Timeline',filters:'',revision:1,onbucket:()=>{},onbounds:()=>{},onfailure});
    const maps=mount(MapServices,{client,photo,ontiles:()=>{},onchanged:()=>{},onfailure});
    expect(maps).not.toContain('Save map provider settings');
    await vi.advanceTimersByTimeAsync(100);
    const allowed=new Set([
      'GET albums','GET roots','GET library/browse','GET settings/thumbnails','GET annotations/photos/1',
      'GET editions/photos/1','GET library/photos/1/metadata','GET library/photos/1/pairs',
      'GET people/list','GET people/photos/1','POST people/context','GET maps/provider','GET tags',
    ]);
    expect(new Set(requests)).toEqual(allowed);
    expect(onfailure).not.toHaveBeenCalled();
  });
  it('does not re-read mounted activity while idle',async()=>{
    vi.mocked(fetch).mockImplementation(async input=>{
      const path=String(input).replace('/api/v1/','');
      requests.push(path);
      if(path==='roots')return new Response(JSON.stringify({roots:[]}));
      if(path==='jobs')return new Response(JSON.stringify({jobs:[],nextBefore:''}));
      if(path==='scans')return new Response(JSON.stringify({scans:[]}));
      throw new Error('Unexpected activity request: '+path);
    });
    mount(JobCenter,{client:clientFor('editor'),revision:1,desktop:false,onfailure});
    await vi.advanceTimersByTimeAsync(1);
    expect(requests.sort()).toEqual(['jobs','roots','scans']);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(requests).toHaveLength(3);
    expect(onfailure).not.toHaveBeenCalled();
  });
  it('does not request the owner-only prototype during non-owner state refreshes',async()=>{
    for(const role of ['viewer','editor']){
      const prototype=await clientFor(role).prototype();
      expect(prototype.enabled).toBe(false);
    }
    expect(requests).toEqual([]);
    vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({enabled:true,count:1,album:0,progress:0,intent:'',smoke:false})));
    expect((await clientFor('owner').prototype()).enabled).toBe(true);
    expect(fetch).toHaveBeenCalledOnce();
    expect(fetch).toHaveBeenCalledWith('/api/v1/prototype',expect.any(Object));
  });
});
