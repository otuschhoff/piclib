<script lang="ts">
  import { onMount, tick, untrack, type Snippet } from 'svelte';
  import { APIError, type Client, type ChangeStack, type ChangeDirection } from './api';
  import { createRefresh } from './refresh';
  import { changeShortcut, changeFailure, changeOutcome } from './changeHistory';
  import PhotoHistory from './PhotoHistory.svelte';
  import { parseBrowseResult, type BrowseItem, type BrowseVariant, type BrowseResult, type RootDTO, type FileDTO, type ImportIntent,type MetadataResult,type RotationDTO,type ViewGroupDTO } from './contracts';
  import { ImagePool, layout, anchoredTop, thumbnailWindow } from './grid';
  import {browsePageSize,resolveGridSelection,selectionChanged} from './gridSelection';
  import SourceDetails from './SourceDetails.svelte';
  import Discovery from './Discovery.svelte';
  import PairPanel from './PairPanel.svelte';
  import MetadataEditor from './MetadataEditor.svelte';
  import OrganizationPreview from './OrganizationPreview.svelte';
  import Migrations from './Migrations.svelte';
  import Preservation from './Preservation.svelte';
  import MetadataSync from './MetadataSync.svelte';
  import DuplicateReview from './DuplicateReview.svelte';
  import Comments from './Comments.svelte';
  import PhotoDescription from './PhotoDescription.svelte';
  import Versions from './Versions.svelte';
  import GroupVersions from './GroupVersions.svelte';
  import Albums from './Albums.svelte';
  import SidebarLabels from './SidebarLabels.svelte';
  import SidebarPlaces from './SidebarPlaces.svelte';
  import SidebarSection from './SidebarSection.svelte';
  import ResizeDivider from './ResizeDivider.svelte';
  import type {LabelSort} from './tags';
  import PeopleView from './PeopleView.svelte';
  import MapServices from './MapServices.svelte';
  import { checkProductionLibrary } from './libraryCheck';
  import PhotoTags from './PhotoTags.svelte';
  import TagFiltersPanel from './TagFilters.svelte';
  import {chooseTagFilter,removeTagFilter,type TagChoice,type TagFilters} from './tagSelection';
  import {setTagMatch} from './tagSelection';
  import CatalogFilter from './CatalogFilter.svelte';
  import LocationFilter from './LocationFilter.svelte';
  import {appendPhotoFilters,validDateRange,type FilterChoice,type MatchMode,type NearbyLocation} from './browseFilters';
  import {refreshViewedPhoto,viewerFilmstrip,viewerSourceKey} from './viewerState';
  import {validateViewerPage,viewerBuffer,viewerPageOffset,viewerScrollStart,viewerWindowOffsets,viewerWindowSize,viewerWindowStart} from './viewerBrowse';
  import {advanceViewerRun,viewerReadAhead,type ViewerDirection,type ViewerRun} from './viewerReadAhead';
  import PhotoLocationPicker from './PhotoLocationPicker.svelte';
  import {photoDisplayTitle,photoFilename,photoType,photoVariant,viewedVariant,refreshVariantSource,refreshViewerTile} from './photoVariants';
  import ViewerViewport from './ViewerViewport.svelte';
  import ViewerRotation from './ViewerRotation.svelte';
  import Icon from './Icon.svelte';
  import PhotoContextMenu from './PhotoContextMenu.svelte';
  import {privacySelection,privacyPhotos,privacyState,privacyLabel,refreshPrivacy} from './photoPrivacy';
  import {saveLabelEdits,type LabelEdit} from './labelEdits';
  import type {TagTarget} from './tagSelection';
  import {defaultSidebarAppearance,type SidebarAppearance} from './sidebarAppearance';
  import TimeScrubber from './TimeScrubber.svelte';
  import DateRangeScrubber from './DateRangeScrubber.svelte';

  let {client,revision,jobRevision=0,desktop,onfailure,onsettings,onactivity=()=>{},requestedFile=null,requestedLabel=null,settingsOpen=false,sidebarAppearance=defaultSidebarAppearance}:{
    client:Client;revision:number;jobRevision?:number;desktop:boolean;onfailure:(cause:unknown)=>void;onsettings:()=>void;onactivity?:()=>void;
    settingsOpen?:boolean;
    sidebarAppearance?:SidebarAppearance;
    requestedLabel?:{tag:TagChoice;nonce:number}|null;
    requestedFile?:{photoId:string;fileId:string;nonce:number}|null;
  }=$props();
  let query=$state(''),search=$state(''),sort=$state('date'),direction=$state('desc'),format=$state(''),status=$state(''),storageFilter=$state<''|'managed'|'unmanaged'>(''),root=$state(''),dirFilter=$state('');
  let dirChoices=$state<ViewGroupDTO[]>([]),dirChoicesBusy=$state(false);
  let dirRequest=0;
  let timelineGroups=$state<ViewGroupDTO[]>([]),timelineRequest=0,pendingJumpIndex=$state<number|null>(null);
  let size=$state(180),fit=$state(false);
  function showLabel(tag:TagChoice){tagFilters=chooseTagFilter({any:[],all:[],exclude:[]},'all',tag);reset(true)}
  function toggleSidebarLabel(tag:TagChoice){
    if([...tagFilters.all,...tagFilters.any].some(item=>item.id===tag.id)){
      tagFilters=removeTagFilter(tagFilters,tag.id);
    }else{
      if(!tagFilters.exclude.some(item=>item.id===tag.id)&&Object.values(tagFilters).flat().length>=100){
        message='Choose at most 100 label filters.';
        return;
      }
      tagFilters=chooseTagFilter(tagFilters,tagFilters.any.length&&!tagFilters.all.length?'any':'all',tag);
    }
    reset(true);
  }
  $effect(()=>{if(requestedLabel)untrack(()=>{if(requestedLabel)showLabel(requestedLabel.tag)})});
  let sidebarOpen=$state(false),filtersOpen=$state(false),toolsOpen=$state(false),infoOpen=$state(true);
  const sidebarId=$props.id();
  let windowWidth=$state(0),sidebarWidth=$state(204),overlaySidebarWidth=$state(230);
  const compactSidebar=$derived(windowWidth>0&&windowWidth<=760);
  const maxSidebarWidth=$derived(compactSidebar?Math.min(360,Math.max(164,windowWidth-40)):360);
  const visibleSidebarWidth=$derived(Math.min(compactSidebar?overlaySidebarWidth:sidebarWidth,maxSidebarWidth));
  let inspectorWidth=$state(340);
  const maxInspectorWidth=$derived(windowWidth?Math.max(340,Math.min(800,windowWidth-340)):800);
  const visibleInspectorWidth=$derived(Math.min(inspectorWidth,maxInspectorWidth));
  let toolSection=$state('sources');
  let toolsPanel:HTMLElement,searchInput:HTMLInputElement,filtersPanel:HTMLDivElement;
  let toolsOpener:HTMLElement|null=null,viewerOpener:HTMLElement|null=null;
  let viewerOriginPhoto='';
  let tagFilters=$state<TagFilters>({any:[],all:[],exclude:[]});
  let labelSort=$state<LabelSort>('name');
  let nameFilter=$state(''),dateFrom=$state(''),dateTo=$state(''),draftDateFrom=$state(''),draftDateTo=$state(''),dateError=$state('');
  let near=$state<NearbyLocation|null>(null),peopleFilters=$state<FilterChoice[]>([]),albumFilters=$state<FilterChoice[]>([]);
  let places=$state({country:'',city:'',placeName:''}),sidebarPeople=$state(false);
  const placeCount=$derived(Object.values(places).filter(Boolean).length);
  let peopleMode=$state<MatchMode>('all'),albumMode=$state<MatchMode>('all'),advancedFilters=$state(false),faceState=$state('');
  let filterPending=$state(false);
  let filterSections=$state({name:true,dates:false,location:false,source:true,albums:false,people:false,tags:false,files:false});
  let filterTimer:ReturnType<typeof setTimeout>;
  let album=$state(''),albumName=$state(''),manualAlbum=$state(false),commentDirty=$state(false);
  let descriptionDirty=$state(false),descriptionSaving=$state(false);
  const chosenAlbums=$derived<FilterChoice[]>(album?[{id:album,label:albumName||'Selected album',smart:!manualAlbum}]:albumFilters);
  const activeDir=$derived(dirFilter.trim());
  const filterCount=$derived([query,nameFilter,root,storageFilter,activeDir,format,status,dateFrom||dateTo,near,faceState].filter(Boolean).length+chosenAlbums.length+peopleFilters.length+placeCount+Object.values(tagFilters).flat().length);
  const hasFilters=$derived(!!(query||nameFilter||root||storageFilter||activeDir||format||status||dateFrom||dateTo||near||placeCount||peopleFilters.length||albumFilters.length||album||faceState||Object.values(tagFilters).some(tags=>tags.length)));
  let width=$state(1000),height=$state(550),top=$state(0),total=$state(0);
  let scrollDirection=$state(0);
  let pages=$state<Record<number,BrowseResult>>({}),failures=$state<Record<number,string>>({});
  let selected=$state(new Map<string,BrowseItem>()),focus=$state(-1);
  const selectedPhotoIds=$derived([...selected.keys()]);
  const selectedBackedPhotoIds=$derived.by(()=>{
    const backed=[...selected.values()].filter(p=>!!p.fileId).map(p=>p.id);
    return backed.length?backed:selectedPhotoIds;
  });
  let selectionRequest:AbortController|null=null;
  let selectionProgress=$state<{count:number;total:number}|null>(null);
  let roots=$state<RootDTO[]>([]),error=$state(''),message=$state(''),poolRevision=$state(0);
  const managedRoots=$derived(roots.filter(r=>r.kind==='managed'));
  const unmanagedRoots=$derived(roots.filter(r=>r.kind!=='managed'));
  const visibleRoots=$derived(storageFilter==='managed'?managedRoots:storageFilter==='unmanaged'?unmanagedRoots:roots);
  $effect(()=>{
    const open=filtersOpen&&filterSections.source,active=client,selectedRoot=root,selectedStorage=storageFilter;
    void revision;void historyRevision;
    if(!open)return;
    const request=++dirRequest;
    dirChoicesBusy=true;
    const params=new URLSearchParams({groups:'dirs'});
    if(selectedRoot)params.set('root',selectedRoot);
    if(selectedStorage)params.set('storage',selectedStorage);
    void active.library.viewGroups(params).then(result=>{
      if(mounted&&client===active&&request===dirRequest)dirChoices=result.groups;
    }).catch(()=>{
      if(mounted&&client===active&&request===dirRequest)dirChoices=[];
    }).finally(()=>{
      if(mounted&&client===active&&request===dirRequest)dirChoicesBusy=false;
    });
  });
  function timelineParams():URLSearchParams{
    const p=new URLSearchParams({groups:'timeline',level:'month',q:search,format,status,root});
    if(storageFilter)p.set('storage',storageFilter);
    if(album)p.set('album',album);
    appendPhotoFilters(p,{name:nameFilter,dir:activeDir,dateFrom:'',dateTo:'',near,people:peopleFilters,peopleMode,albums:albumFilters,albumMode});
    for(const [k,v] of Object.entries(places))if(v)p.set(k,v);
    if(faceState)p.set('faceState',faceState);
    for(const [kind,tags] of Object.entries(tagFilters))if(tags.length)p.set('tag'+kind[0]!.toUpperCase()+kind.slice(1),tags.map(tag=>tag.id).join(','));
    return p;
  }
  function sameTimelineGroups(a:ViewGroupDTO[],b:ViewGroupDTO[]):boolean{
    if(a.length!==b.length)return false;
    for(let i=0;i<a.length;i++){
      if(a[i]!.key!==b[i]!.key||a[i]!.count!==b[i]!.count)return false;
    }
    return true;
  }
  async function loadTimeline(p:URLSearchParams):Promise<void>{
    const active=client,req=++timelineRequest;
    const collected:ViewGroupDTO[]=[];
    let after='';
    for(let page=0;page<4;page++){
      const q=new URLSearchParams(p);
      if(after)q.set('after',after);
      const res=await active.library.viewGroups(q);
      if(!mounted||client!==active||req!==timelineRequest)return;
      collected.push(...res.groups);
      if(!res.more||!res.groups.length)break;
      after=res.groups.at(-1)?.key??'';
      if(!after)break;
    }
    if(mounted&&client===active&&req===timelineRequest&&!sameTimelineGroups(timelineGroups,collected))timelineGroups=collected;
  }
  $effect(()=>{
    void revision;void historyRevision;
    const p=timelineParams();
    if(mounted)void loadTimeline(p).catch(()=>{});
  });
  function applyScrubDateRange(from:string,to:string):void{
    dateFrom=from;dateTo=to;draftDateFrom=from;draftDateTo=to;dateError='';
    changeFilters();
  }
  function jumpToTimelineIndex(index:number,ensureDateSort:boolean):void{
    if(ensureDateSort&&sort!=='date'){
      sort='date';
      pendingJumpIndex=index;
      changeFilters();
      return;
    }
    if(!viewport||total<=0)return;
    const clamped=Math.max(0,Math.min(total-1,index));
    const row=Math.floor(clamped/Math.max(1,geometry.columns));
    const maxScroll=Math.max(0,geometry.height-height);
    const targetTop=Math.max(0,Math.min(maxScroll,row*geometry.rowHeight));
    scrollDirection=Math.sign(targetTop-top);
    top=targetTop;
    viewport.scrollTop=targetTop;
  }
  $effect(()=>{
    if(pendingJumpIndex!==null&&sort==='date'&&!awaiting&&total>0&&viewport){
      const idx=pendingJumpIndex;
      pendingJumpIndex=null;
      jumpToTimelineIndex(idx,false);
    }
  });
  const scopeName=$derived(album?albumName||'Album':albumFilters.length===1?albumFilters[0]!.label:albumFilters.length?`${albumFilters.length} albums`:root?roots.find(r=>r.id===root)?.name??'Folder':'All photos');
  const optionsAlbum=$derived(album||(albumFilters.length===1?albumFilters[0]!.id:''));
  let albumsPanel:ReturnType<typeof Albums>;
  let viewer=$state<BrowseItem|null>(null),previewError=$state(''),zoom=$state(1);
  let viewerCenter={x:.5,y:.5};
  let viewerTile=$state<BrowseItem|null>(null);
  let viewerPhotos=$state<BrowseItem[]>([]);
  type ViewerBrowse={query:string;revision:string;total:number;client:Client;principal:string;role:string};
  let viewerBrowse=$state.raw<ViewerBrowse|null>(null);
  let viewerPages=$state.raw<Record<number,BrowseResult>>({});
  let viewerPosition=$state(-1),stripStart=$state(0),linkedViewerPhoto=$state(false);
  let stripLoading=$state(false),stripError=$state(''),stripChanged=$state(false);
  let stripController:AbortController|undefined;
  let retryStrip:(()=>void)|undefined;
  let pendingViewerMove:{request:number;direction:ViewerDirection}|undefined;
  let previewState=$state<'loading'|'ready'|'error'>('loading'),viewerError=$state('');
  let metadataDirty=$state(false),versionsDirty=$state(false);
  let contextMenu=$state<{photos:BrowseItem[];x:number;y:number}|null>(null);
  let contextOpener:HTMLElement|null=null;
  let contextLabelsBusy=$state(false);
  let privacyBusy=$state(false),privacyError=$state(''),privacyMessage=$state('');
  let viewerMetadata=$state<MetadataResult|null>(null),viewerMetadataError=$state(false);
  let viewerEditsRevision=$state(0);
  let viewerFiles=$state<FileDTO[]>([]);
  const viewerOtherPaths=$derived(viewerFiles.filter(f=>f.path&&f.path!==viewer?.path));
  $effect(()=>{
    const id=viewer?.id,openInfo=infoOpen,active=client;
    void revision;void historyRevision;
    if(!id||!openInfo){viewerFiles=[];return}
    let cancelled=false;
    void active.library.files(id).then(res=>{if(!cancelled&&viewer?.id===id)viewerFiles=res.files}).catch(()=>{if(!cancelled&&viewer?.id===id)viewerFiles=[]});
    return()=>{cancelled=true};
  });
  const viewerDirty=$derived(commentDirty||descriptionDirty||metadataDirty||versionsDirty);
  let viewLabelsDirty=$state(false), bulkLabelsDirty=$state(false);
  let stack=$state<ChangeStack>(), stackLoading=$state(false), replayBusy=$state(false), restoreBusy=$state(false);
  let stackError=$state(''), stackReadError=$state(''), stackNotice=$state(''), historyRevision=$state(0);
  let stackRequest=0;
  const historyBlocked=$derived(viewerDirty || viewLabelsDirty || bulkLabelsDirty);
  const changingHistory=$derived(replayBusy || restoreBusy || contextLabelsBusy || descriptionSaving);
  const contextLabelsBlocked=$derived(historyBlocked || changingHistory || privacyBusy);

  $effect(() => {
    void revision; void historyRevision; void client.principalId;
    if (client.canEdit) void loadStack();
    else { stack=undefined; stackError=''; stackReadError=''; stackNotice=''; }
    return () => { stackRequest++; };
  });

  async function loadStack() {
    const request=++stackRequest;
    stackLoading=true; stackReadError='';
    try {
      const current=await client.changeStack();
      if(request===stackRequest)stack=current;
    }catch(cause){
      if(request===stackRequest){stack=undefined;stackReadError=changeFailure(cause)}
    }finally{
      if(request===stackRequest)stackLoading=false;
    }
  }
  function canReplay(direction:ChangeDirection) {
    return client.canEdit && !settingsOpen && !historyBlocked && !changingHistory && !stackLoading && !!stack?.[direction];
  }
  function refreshHistory() {
    stackRequest++;
    stackLoading=client.canEdit;
    client.invalidateReads();
    historyRevision++;
  }
  function historyApplied() {
    refreshHistory();
    reset(false,true);
  }
  async function replay(direction:ChangeDirection) {
    if(!canReplay(direction) || !stack)return;
    const version=stack.version, actor=client.principalId;
    stackRequest++;
    replayBusy=true;stackError='';stackNotice='';
    try{
      const receipt=await client.replayStack(version,direction);
      if(!mounted || client.principalId!==actor)return;
      stackNotice=changeOutcome(direction==='undo'?'Undo':'Redo',receipt);
      historyApplied();
    }catch(cause){
      if(!mounted || client.principalId!==actor)return;
      stackError=changeFailure(cause);
      refreshHistory();
    }finally{replayBusy=false}
  }
  let intent=$state<ImportIntent|null>(null),browserIntent=$state(false);
  let addFlow=$state<'scan'|'copy'|'takeout'|null>(null);
  let sourceWorkspace=$state<'add'|'sources'|'repair'>('add');
  let viewport:HTMLDivElement;
  let gridHeaderHeight=$state(0),gridActionsHeight=$state(0);
  let dialog=$state<HTMLDialogElement>();
  let importDialog=$state<HTMLDialogElement>();
  let awaiting=$state(true),previewNonce=$state(0);
  const previewIdentity=$derived(viewer?viewerSourceKey(viewer,previewNonce):'');
  const active=new Map<number,AbortController>();
  let refreshPages=$state.raw<Record<number,BrowseResult>|null>(null);
  const retainedRefreshMessage='Photo refresh failed. Previously loaded photos remain visible and may be out of date.';
  let retainedRefreshTimedOut=$state(false);
  const pool=new ImagePool(()=>{poolRevision++},fetch,key=>{
    const [file,revision]=key.split('/');
    return `/api/v1/media/files/${encodeURIComponent(file!)}/thumbnail?revision=${encodeURIComponent(revision!)}`;
  },45000);
  let catalogRevision=$state('');
  let mounted=false,generation=0,dirty=false,seenIntent='',anchor=-1;
  let refreshingRoots=false,grantStamp='',activeRootIds=new Set<string>();
  let refreshingThumbnailSettings=false;
  let thumbnailSettingsReady=$state(false);
  const selectionReady=$derived(!!total&&!awaiting&&!refreshPages&&!filterPending&&query===search&&
    !!catalogRevision&&Object.values(pages)[0]?.revision===catalogRevision);
  let debounce:ReturnType<typeof setTimeout>;
  let layoutEpoch=0,layoutAnchor:{index:number;fraction:number}|null=null;
  const geometry=$derived(layout(total,width,height,size,top,false,true));
  const currentTopIndex=$derived(total>0?Math.min(total-1,Math.max(0,Math.floor(top/Math.max(1,geometry.rowHeight))*geometry.columns)):0);
  const photosAbove=$derived(top>1);
  const photosBelow=$derived(geometry.height-height-top>1);
  const readAhead=$derived(thumbnailWindow(total,geometry,top,height,scrollDirection));
  const rows=$derived(Array.from({length:Math.max(0,geometry.last-geometry.first)},(_,i)=>geometry.first+i));
  const visible=$derived.by(()=>{
    const result:{index:number;photo:BrowseItem}[]=[];
    for(let i=geometry.start;i<geometry.end;i++){const photo=at(i);if(photo)result.push({index:i,photo})}
    return result;
  });
  const viewerNavigation=$derived(viewer&&viewerTile&&viewer.id===viewerTile.id?photoVariant(viewerTile,viewer):viewerTile);
  const filmstrip=$derived.by(()=>{
    if(!viewerBrowse)return viewerFilmstrip([],viewerPhotos,viewerNavigation);
    const items:BrowseItem[]=[];
    for(let i=stripStart;i<Math.min(viewerBrowse.total,stripStart+viewerWindowSize);i++){
      const photo=viewerAt(i);
      if(photo)items.push(viewerNavigation?.id===photo.id?viewerNavigation:photo);
    }
    if(linkedViewerPhoto&&viewerNavigation)items.unshift(viewerNavigation);
    return items;
  });
  const viewerIndex=$derived(filmstrip.findIndex(photo=>photo.id===viewerTile?.id));
  const bufferedThumbnails=$derived.by(()=>{
    const scope=viewerBrowse;
    if(!scope)return [];
    const {first,end}=viewerBuffer(stripStart,scope.total),items:BrowseItem[]=[];
    for(let i=first;i<end;i++){
      if(i>=stripStart&&i<stripStart+viewerWindowSize)continue;
      const photo=viewerAt(i);
      if(photo)items.push(photo);
    }
    return items;
  });
  const canMoveViewer=(delta:ViewerDirection)=>viewerBrowse
    ? viewerTarget(delta)>=0&&viewerTarget(delta)<viewerBrowse.total
    : viewerIndex>=0&&!!filmstrip[viewerIndex+delta];
  let viewerRun=$state<ViewerRun|null>(null);
  const previewWarmTargets=$derived(viewerReadAhead(filmstrip,viewerIndex,viewer?.fileId??'',viewerRun).map(photo=>media(photo,'preview')).join('\n'));
  const recentWarmups=$derived.by(()=>{
    // Drop hints when the viewer closes or the access context changes.
    void client.principalId;void client.accessRole;
    return viewer===null?null:new Map<string,number>();
  });
  $effect(()=>{
    const targets=previewWarmTargets,identity=previewIdentity,times=recentWarmups;
    if(!identity||previewState!=='ready'||!targets||!times||!client.principalId)return;
    const controller=new AbortController();
    const timer=setTimeout(async()=>{
      if(document.hidden)return;
      for(const url of targets.split('\n')){
        if(controller.signal.aborted||document.hidden)return;
        if(performance.now()-(times.get(url)??-Infinity)<30000)continue;
        try{
          const response=await fetch(url,{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(15000)]),credentials:'same-origin',priority:'low'});
          // The derivative is already generated when headers arrive. Opening it still checks access.
          await response.body?.cancel();
          if(response.ok&&!controller.signal.aborted){
            times.delete(url);times.set(url,performance.now());
            const oldest=times.keys().next();
            if(times.size>48&&!oldest.done)times.delete(oldest.value);
          }else if(!response.ok)console.debug('Viewer preview warmup returned HTTP',response.status);
        }catch(cause){
          if(!controller.signal.aborted)console.debug('Viewer preview warmup did not complete',cause);
        }
      }
    },(viewerRun?.steps??0)>1?120:350);
    return ()=>{clearTimeout(timer);controller.abort()};
  });
  let stripElement=$state<HTMLDivElement>();
  let stripWidth=$state(0);
  let stripHeight=$state(0);
  let viewerChromeHeight=$state(0);
  let viewerFeedbackHeight=$state(0);
  const viewerOverlaid=$derived(previewState==='ready'&&zoom>1);
  let stripAdjusting=false;
  let stripLeft=0,stripDirection=0;
  $effect(()=>{
    const id=viewerTile?.id,strip=stripElement,width=stripWidth;
    if(!id||!strip||!width)return;
    centerFilmstrip(id,strip,width);
  });
  function centerFilmstrip(id:string,strip:HTMLDivElement,width=strip.clientWidth):void{
    const button=strip.querySelector<HTMLButtonElement>(`[data-viewer-thumbnail="${CSS.escape(id)}"]`);
    if(button){
      strip.scrollLeft+=button.getBoundingClientRect().left-strip.getBoundingClientRect().left+(button.offsetWidth-width)/2;
      stripLeft=strip.scrollLeft;stripDirection=0;
    }
  }
  function at(index:number):BrowseItem|undefined{return pages[Math.floor(index/browsePageSize)*browsePageSize]?.items[index%browsePageSize]}
  function viewerAt(index:number):BrowseItem|undefined{
    const offset=viewerPageOffset(index);
    return viewerPages[offset]?.items[index-offset];
  }
  function viewerTarget(delta:ViewerDirection):number{
    return linkedViewerPhoto&&delta===1?viewerPosition:viewerPosition+delta;
  }
  function clearViewerBrowse():void{
    stripController?.abort();stripController=undefined;
    viewerBrowse=null;viewerPages={};viewerPosition=-1;linkedViewerPhoto=false;stripStart=0;
    stripLoading=false;stripError='';stripChanged=false;retryStrip=undefined;pendingViewerMove=undefined;
    stripLeft=0;stripDirection=0;
  }
  function sameViewerScope(scope:ViewerBrowse):boolean{
    return viewerBrowse===scope&&client===scope.client&&client.principalId===scope.principal&&client.accessRole===scope.role;
  }
  $effect(()=>{
    const scope=viewerBrowse;
    if(scope&&!sameViewerScope(scope))untrack(clearViewerBrowse);
  });
  $effect(()=>{
    const scope=viewerBrowse,start=stripStart;
    if(!scope||stripLoading||stripError)return;
    const {first,end}=viewerBuffer(start,scope.total);
    if(end<=first)return;
    const offsets=[...new Set([viewerPageOffset(first),viewerPageOffset(end-1)])];
    if(offsets.some(offset=>!viewerPages[offset]))untrack(()=>void loadStrip(start,()=>{},offsets));
  });
  async function loadStrip(start:number,apply:()=>void,buffer:number[]=[]):Promise<void>{
    const scope=viewerBrowse;
    if(!scope||!sameViewerScope(scope))return;
    const offsets=[...new Set([...viewerWindowOffsets(start,scope.total),...buffer])];
    const missing=offsets.filter(offset=>!viewerPages[offset]);
    if(!missing.length){apply();return}
    if(stripLoading||stripChanged)return;
    const controller=new AbortController();stripController=controller;
    stripLoading=true;stripError='';retryStrip=()=>void loadStrip(start,apply,buffer);
    try{
      const next={...viewerPages};
      for(const offset of missing){
        const query=new URLSearchParams(scope.query);
        query.set('at',String(offset));
        const signal=AbortSignal.any([controller.signal,AbortSignal.timeout(15000)]);
        const response=await fetch('/api/v1/library/browse?'+query,{credentials:'same-origin',signal});
        if(response.status===409){
          if(sameViewerScope(scope))stripChanged=true;
          throw Error('Photo results changed. Reopen the viewer to continue with the updated results.');
        }
        if(!response.ok)throw new APIError(`Filmstrip HTTP ${response.status}`,response.status,response.headers.get('X-Piclib-Host')??'',response.status===401?'unauthenticated':'');
        const page=parseBrowseResult(await response.json());
        validateViewerPage(page,offset,scope);
        next[offset]=page;
      }
      if(controller.signal.aborted||!sameViewerScope(scope))return;
      const keep=new Set([...offsets,...viewerWindowOffsets(stripStart,scope.total),viewerPageOffset(viewerPosition)]);
      for(const offset of Object.keys(next).map(Number).sort((a,b)=>Math.abs(a-start)-Math.abs(b-start)).slice(0,4))keep.add(offset);
      viewerPages=Object.fromEntries(Object.entries(next).filter(([offset])=>keep.has(Number(offset))));
      retryStrip=undefined;
      apply();
    }catch(cause){
      if(!controller.signal.aborted&&sameViewerScope(scope)){
        stripError=cause instanceof Error?cause.message:String(cause);
        if(cause instanceof APIError)onfailure(cause);
      }
    }finally{
      if(stripController===controller){
        stripController=undefined;stripLoading=false;
        const pending=pendingViewerMove;pendingViewerMove=undefined;
        if(pending&&!stripError&&pending.request===viewerRequest)moveViewer(pending.direction);
        else if(!stripError&&stripDirection)advanceFilmstrip();
      }
    }
  }
  function scrollFilmstrip(event:Event):void{
    const strip=stripElement;
    if(!strip||event.currentTarget!==strip||stripAdjusting)return;
    const delta=strip.scrollLeft-stripLeft;
    stripLeft=strip.scrollLeft;
    if(!delta)return;
    stripDirection=Math.sign(delta);
    advanceFilmstrip();
  }
  function advanceFilmstrip():void{
    const scope=viewerBrowse,strip=stripElement;
    if(!scope||!strip||stripAdjusting)return;
    const nextStart=()=>viewerScrollStart(stripStart,scope.total,strip.scrollLeft,strip.scrollWidth-strip.clientWidth,strip.clientWidth,stripDirection);
    const start=nextStart(),before=stripStart;
    if(start===before)return;
    if(stripError&&viewerWindowOffsets(start,scope.total).some(offset=>!viewerPages[offset]))return;
    void loadStrip(start,()=>{
      if(stripStart!==before||!strip.isConnected||nextStart()!==start)return;
      const anchor=viewerAt(Math.max(before,start));
      if(!anchor)return;
      const selector=`[data-viewer-thumbnail="${CSS.escape(anchor.id)}"]`;
      const oldLeft=strip.querySelector(selector)?.getBoundingClientRect().left;
      if(oldLeft===undefined)return;
      stripAdjusting=true;stripStart=start;
      void tick().then(()=>{
        const left=strip.querySelector(selector)?.getBoundingClientRect().left;
        if(left!==undefined)strip.scrollLeft+=left-oldLeft;
        stripLeft=strip.scrollLeft;
        stripAdjusting=false;
      });
    });
  }
  function key(photo:BrowseItem):string{return `${photo.fileId}/${photo.sourceRevision}`}
  function thumbnailUnavailable(photo:BrowseItem):string{
    if(photo.status==='missing')return 'Source file is missing';
    if(photo.status==='revoked'||photo.status==='retired')return 'Source folder disconnected';
    return '';
  }
  function image(photo:BrowseItem){void poolRevision;const unavailable=thumbnailUnavailable(photo);return unavailable?{url:'',error:unavailable}:pool.get(key(photo))}
  function media(photo:BrowseItem,kind:'preview'|'original'):string{return `/api/v1/media/files/${encodeURIComponent(photo.fileId)}/${kind}?revision=${encodeURIComponent(photo.sourceRevision)}`}
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function parameters(offset:number):URLSearchParams{
    const p=new URLSearchParams({q:search,sort,direction,format,status,root,at:String(offset),limit:String(browsePageSize),coalesce:'true'});
    if(storageFilter)p.set('storage',storageFilter);
    if(catalogRevision)p.set('revision',catalogRevision);
    if(album)p.set('album',album);
    appendPhotoFilters(p,{name:nameFilter,dir:activeDir,dateFrom,dateTo,near,people:peopleFilters,peopleMode,albums:albumFilters,albumMode});
    for(const [key,value] of Object.entries(places))if(value)p.set(key,value);
    if(faceState)p.set('faceState',faceState);
    for(const [kind,tags] of Object.entries(tagFilters))if(tags.length)p.set('tag'+kind[0]!.toUpperCase()+kind.slice(1),tags.map(tag=>tag.id).join(','));
    return p;
  }
  function choosePerson(value:string,state:string,label=''):void{peopleFilters=value?[{id:value,label}]:[];peopleMode='all';faceState=value?'':state;reset(true)}
  function chooseAlbums(choices:FilterChoice[]):void{
    if(choices.length===1){const choice=choices[0]!;selectAlbum(choice.id,!choice.smart,choice.label);return}
    albumFilters=choices;album='';albumName='';manualAlbum=false;if(sort==='album'){sort='date';direction='desc'}reset(true);
  }
  function applyDates():void{
    if(!validDateRange(draftDateFrom,draftDateTo)){dateError='Choose valid dates with the end on or after the start. Your previous dates are still applied.';return}
    dateError='';dateFrom=draftDateFrom;dateTo=draftDateTo;queueFilters();
  }
  function changeAdvanced(value:boolean):void{
    advancedFilters=value;
    if(!value){
      peopleMode='all';albumMode='all';
      tagFilters=setTagMatch(tagFilters,'all');
      reset(true);
    }
  }
  function updatePages():void{
    if(!mounted)return;
    const required=awaiting?[0]:readAhead.requiredPages;
    const needed=refreshPages?required:awaiting?[0]:readAhead.pages;
    for(const [offset,c]of active)if(!needed.includes(offset))c.abort();
    const missing=required.filter(offset=>!(refreshPages??pages)[offset]&&!failures[offset]&&!active.has(offset));
    let reclaim=Math.max(0,Math.min(2,missing.length)-Math.max(0,2-active.size));
    for(const [offset,controller]of active){
      if(reclaim>0&&!required.includes(offset)&&!controller.signal.aborted){controller.abort();reclaim--}
    }
    for(const offset of needed){
      if(active.size>=2||(refreshPages??pages)[offset]||failures[offset]||active.has(offset))continue;
      const controller=new AbortController(),epoch=generation;
      let timeout=false;
      const timer=setTimeout(()=>{if(!controller.signal.aborted){timeout=true;controller.abort()}},15000);
      pool.setPaused(true);
      active.set(offset,controller);
      void fetch('/api/v1/library/browse?'+parameters(offset),{signal:controller.signal,credentials:'same-origin',priority:required.includes(offset)?'auto':'low'})
        .then(async response=>{
          const value:unknown=await response.json();
          if(!mounted||epoch!==generation||controller.signal.aborted)return;
          if(response.status===409){message='Library changed; refreshing the current window without clearing selection.';reset(false,refreshPages!==null||!readAhead.requiredPages.includes(offset));return}
          if(!response.ok)throw new APIError(`Library HTTP ${response.status}: ${JSON.stringify(value)}`,response.status,response.headers.get('X-Piclib-Host')??'',response.status===401?'unauthenticated':'');
          const page=parseBrowseResult(value);
          if(page.offset!==offset||page.items.length>browsePageSize||page.total<0)throw Error('Invalid browse window');
          if(refreshPages&&catalogRevision&&catalogRevision!==page.revision){reset(false,true);return}
          catalogRevision=page.revision;
          if(refreshPages){
            refreshPages={...refreshPages,[offset]:page};
            const offsets=readAhead.requiredPages;
            if(!offsets.every(at=>refreshPages?.[at]))return;
          }
          const refreshed=refreshPages;
          const next=refreshed??{...pages,[offset]:page};
          refreshPages=null;total=page.total;awaiting=false;
          const offsets=Object.keys(next).map(Number).sort((a,b)=>Math.abs(a-geometry.start)-Math.abs(b-geometry.start));
          for(const stale of offsets.slice(6))delete next[stale];
          pages=next;
          if(refreshed)retainedRefreshTimedOut=false;
          if(message===retainedRefreshMessage)message='';
          if(viewer){
            const current=viewer,items=Object.values(next).flatMap(result=>result.items);
            const refreshed=items.find(x=>x.id===viewerTile?.id)||items.find(x=>viewedVariant(x,current));
            if(refreshed){
              const member=viewedVariant(refreshed,current);
              if(member){
                const next=refreshViewedPhoto(current,member);
                if(current.sourceRevision!==next.sourceRevision){previewState='loading';previewError=''}
                viewer=next;
              }
              viewerTile=viewerTile?refreshViewerTile(viewerTile,refreshed):refreshed;
              viewerPhotos=viewerFilmstrip(viewerPhotos,[],viewerTile);
            }
          }
          let updatedSelection:Map<string,BrowseItem>|undefined;
          for(const p of refreshed?Object.values(refreshed).flatMap(window=>window.items):page.items){
            const previous=selected.get(p.id);
            if(previous&&previous!==p)(updatedSelection??=new Map(selected)).set(p.id,p);
          }
          if(updatedSelection)selected=updatedSelection;
          if(top>Math.max(0,geometry.height-height)){top=Math.max(0,geometry.height-height);viewport.scrollTop=top}
        })
        .catch((cause:unknown)=>{
          if(mounted&&epoch===generation&&(!controller.signal.aborted||timeout)){
            const retainedTimeout=timeout&&refreshPages!==null;
            if(refreshPages){
              refreshPages=null;generation++;
              for(const pending of active.values())pending.abort();
              if(!retainedTimeout)message=retainedRefreshMessage;
            }
            const failure=timeout?new Error('Library request timed out'):cause;
            failures={...failures,[offset]:String(failure)};
            if(retainedTimeout)retainedRefreshTimedOut=true;
            else fail(failure);
          }
        })
        .finally(()=>{
          clearTimeout(timer);if(active.get(offset)===controller)active.delete(offset);updatePages();
          if(mounted&&dirty&&!refreshPages&&!awaiting){dirty=false;void catalogRefresh.request()}
        });
    }
    pool.setPaused(active.size>0);
  }
  function reset(toStart:boolean,retain=false):void{
    cancelSelection(selectionChanged);
    anchor=-1;
    clearTimeout(filterTimer);filterPending=false;
    generation++;catalogRevision='';
    const keep=retain&&!toStart&&Object.keys(pages).length>0;
    refreshPages=keep?{}:null;awaiting=!keep;
    for(const controller of active.values())controller.abort();
    if(!keep){pages={};retainedRefreshTimedOut=false}
    failures={};
    if(toStart){layoutEpoch++;layoutAnchor=null;top=0;scrollDirection=0;focus=-1;if(viewport)viewport.scrollTop=0}
    updatePages();
  }
  function changeStorage(value:''|'managed'|'unmanaged'):void{
    storageFilter=value;
    if(root&&!roots.some(r=>r.id===root&&(value===''||(value==='managed'?r.kind==='managed':r.kind!=='managed'))))root='';
    changeFilters();
  }
  function changeFilters():void{reset(true)}
  async function resize(nextWidth:number,nextHeight:number,nextSize=size):Promise<void>{
    const origin=layoutAnchor??{index:Math.floor(top/geometry.rowHeight)*geometry.columns,fraction:top%geometry.rowHeight/geometry.rowHeight};
    layoutAnchor=origin;const epoch=++layoutEpoch;
    width=Math.max(200,nextWidth);height=nextHeight;size=nextSize;
    await tick();
    if(!mounted||epoch!==layoutEpoch)return;
    top=anchoredTop(origin.index,origin.fraction,geometry.columns,geometry.rowHeight);viewport.scrollTop=top;layoutAnchor=null;
  }
  function changeSize(value:number):Promise<void>{return resize(width,height,value)}
  function cancelSelection(notice=''):void{
    if(!selectionRequest)return;
    selectionRequest.abort();selectionRequest=null;selectionProgress=null;
    if(notice)message=notice;
  }
  async function selectRange(first:number,last:number,replace:boolean):Promise<void>{
    if(!selectionReady||!catalogRevision)return;
    cancelSelection();
    closeContext(false);
    const controller=new AbortController(),snapshot={revision:catalogRevision,total};
    const scope=parameters(0);
    selectionRequest=controller;
    selectionProgress={count:0,total:Math.abs(last-first)+1};
    try{
      const range=await resolveGridSelection(first,last,snapshot,async offset=>{
        const cached=pages[offset];
        if(cached?.revision===snapshot.revision)return cached;
        const p=new URLSearchParams(scope);p.set('at',String(offset));
        const response=await fetch('/api/v1/library/browse?'+p,{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(15000)]),credentials:'same-origin',priority:'low'});
        if(response.status===409){
          if(!controller.signal.aborted)reset(false,true);
          controller.signal.throwIfAborted();
        }
        if(!response.ok)throw new APIError(`Unable to load photo selection (HTTP ${response.status}).`,response.status,response.headers.get('X-Piclib-Host')??'',response.status===401?'unauthenticated':'');
        return parseBrowseResult(await response.json());
      },controller.signal,count=>{if(selectionProgress)selectionProgress.count=count});
      if(controller.signal.aborted)return;
      if(!selectionReady||snapshot.revision!==catalogRevision||snapshot.total!==total)throw Error(selectionChanged);
      if(replace){selected=range;anchor=-1}
      else selected=new Map([...selected,...range]);
      message='';
    }catch(cause){
      if(controller.signal.aborted)return;
      if(cause instanceof APIError&&cause.status===401)onfailure(cause);
      message=cause instanceof DOMException&&cause.name==='TimeoutError'?'Loading the photo selection timed out. Your previous selection was kept.':cause instanceof Error?cause.message:String(cause);
    }finally{
      if(selectionRequest===controller){selectionRequest=null;selectionProgress=null}
    }
  }
  function selectAll():void{if(selectionReady)void selectRange(0,total-1,true)}
  function select(index:number,event:{shiftKey:boolean;metaKey:boolean;ctrlKey:boolean}):void{
    if(event.shiftKey&&anchor>=0){
      if(selectionReady){focus=index;void selectRange(anchor,index,false)}
      return;
    }
    const photo=at(index);if(!photo)return;
    cancelSelection();
    const next=event.metaKey||event.ctrlKey||event.shiftKey?new Map(selected):new Map<string,BrowseItem>();
    if((event.metaKey||event.ctrlKey)&&next.has(photo.id))next.delete(photo.id);
    else next.set(photo.id,photo);
    selected=next;focus=index;if(!event.shiftKey)anchor=index;
  }
  function leaveDraft():boolean{
    if(descriptionSaving)return false;
    if(viewerDirty&&!confirm('Discard unsaved photo edits (description, comments, metadata or version titles) before leaving this picture?'))return false;
    commentDirty=false;descriptionDirty=false;metadataDirty=false;versionsDirty=false;return true;
  }
  function closeContext(restoreFocus:boolean):void{
    contextMenu=null;
    if(restoreFocus&&contextOpener?.isConnected)contextOpener.focus();
  }
  function showContext(photo:BrowseItem,opener:HTMLElement,x:number,y:number):void{
    if(!client.canEdit)return;
    contextOpener=opener;contextMenu={photos:privacySelection(photo,selected),x,y};
  }
  function contextPointer(event:MouseEvent,photo:BrowseItem):void{
    if(!client.canEdit||!(event.currentTarget instanceof HTMLElement))return;
    event.preventDefault();
    showContext(photo,event.currentTarget,event.clientX,event.clientY);
  }
  function contextKeyboard(event:KeyboardEvent,photo:BrowseItem,opener:HTMLElement):void{
    if(!client.canEdit||!(event.key==='ContextMenu'||event.shiftKey&&event.key==='F10'))return;
    event.preventDefault();event.stopPropagation();
    const rect=opener.getBoundingClientRect();
    showContext(photo,opener,rect.left,rect.bottom);
  }
  async function changeContextLabel(edit:LabelEdit,targets:TagTarget[]):Promise<string>{
    if(!client.canEdit||contextLabelsBlocked)return 'Finish the current edit or change before updating labels.';
    const actor=client.principalId;
    const active=()=>mounted&&client.canEdit&&client.principalId===actor;
    contextLabelsBusy=true;
    try{
      const {results}=await saveLabelEdits(client.library,[edit],targets,active,undefined,(input,group)=>client.mutateGroupedTags(input,group));
      if(!active())return '';
      const result=results[0];
      if(result?.changed||result?.issues.length||result?.error)historyApplied();
      if(!result)return 'The label change was not confirmed.';
      if(result.issues.length||result.error){
        const detail=[result.error,result.issues[0]?.message].filter(Boolean).join(' ');
        return `Label update incomplete: ${result.changed} changed, ${result.issues.length} not confirmed. ${detail}`.trim();
      }
      return '';
    }catch(cause){return cause instanceof Error?cause.message:String(cause)}
    finally{contextLabelsBusy=false}
  }
  async function changePrivacy(photos:BrowseItem[],value:boolean):Promise<void>{
    if(!client.isOwner||privacyBusy||viewerDirty||contextLabelsBusy)return;
    if(photos.length>200){message='Change privacy for up to 200 selected photos at a time. Narrow your selection and try again.';closeContext(true);return}
    closeContext(true);privacyBusy=true;privacyError='';privacyMessage='';
    try{
      const result=await client.library.setPhotoPrivacy(privacyPhotos(photos),value);
      if(!mounted)return;
      const refresh=(item:BrowseItem)=>refreshPrivacy(item,result.photos);
      pages=Object.fromEntries(Object.entries(pages).map(([offset,page])=>[offset,{...page,items:page.items.map(refresh)}]));
      selected=new Map([...selected].map(([id,item])=>[id,refresh(item)]));
      viewerPhotos=viewerPhotos.map(refresh);
      if(viewerTile)viewerTile=refresh(viewerTile);
      if(viewer){viewer=refresh(viewer);viewerEditsRevision++}
      privacyMessage=photos.length>1?(value?`${photos.length} selected pictures are private. Only the owner can see them.`:`${photos.length} selected pictures are public. Editors and viewers can see them again.`):(value?'Picture is private. Only the owner can see it.':'Picture is public. Editors and viewers can see it again.');
      if(result.photos.length>photos.length)privacyMessage+=' Available JPEG and ORF variants were updated together.';
      message=privacyMessage;reset(false);
    }catch(cause){
      privacyError='Privacy was not changed. '+(cause instanceof Error?cause.message:String(cause));
      fail(cause);
    }finally{privacyBusy=false}
  }
  let viewerRequest=0;
  async function closeViewer(){
    if(!leaveDraft())return;
    closeContext(false);
    clearViewerBrowse();viewerRequest++;viewer=null;viewerTile=null;viewerPhotos=[];await tick();
    const origin=viewerOriginPhoto?viewport?.querySelector<HTMLButtonElement>(`[data-photo-id="${CSS.escape(viewerOriginPhoto)}"]`):null;
    if(viewerOpener?.isConnected&&viewerOpener.getClientRects().length)viewerOpener.focus();
    else (origin??viewport??searchInput)?.focus();
  }
  function open(photo:BrowseItem,tile:BrowseItem=photo,direction?:ViewerDirection,index?:number):void{
    if(viewer?.id!==photo.id&&!leaveDraft())return;
    viewerRun=direction&&viewer?advanceViewerRun(viewerRun,direction,performance.now()):null;
    const focused=document.activeElement;
    const navigationControl=focused?.matches('[data-viewer-previous]')?'[data-viewer-previous]':focused?.matches('[data-viewer-next]')?'[data-viewer-next]':null;
    closeContext(false);privacyError='';privacyMessage='';
    if(!viewer){viewerOpener=document.activeElement instanceof HTMLElement?document.activeElement:null;viewerOriginPhoto=viewerOpener?.dataset.photoId??''}
    if(viewerBrowse){
      if(index===undefined&&viewerTile?.id!==tile.id){
        const page=Object.values(viewerPages).find(page=>page.items.some(item=>item.id===tile.id));
        if(page)index=page.offset+page.items.findIndex(item=>item.id===tile.id);
        else linkedViewerPhoto=true;
      }
      if(index!==undefined){viewerPosition=index;linkedViewerPhoto=false}
    }
    else if(viewer)viewerPhotos=viewerFilmstrip(viewerPhotos,[],tile);
    else {
      const page=Object.values(pages).find(page=>page.items.some(item=>item.id===tile.id));
      const position=page?page.offset+page.items.findIndex(item=>item.id===tile.id):undefined;
      if(page&&position!==undefined){
        const query=parameters(0);query.set('revision',page.revision);
        viewerBrowse={query:query.toString(),revision:page.revision,total:page.total,client,principal:client.principalId,role:client.accessRole};
        viewerPages=Object.fromEntries(Object.entries(pages).filter(([,candidate])=>candidate.revision===page.revision&&candidate.total===page.total));
        viewerPosition=position;stripStart=viewerWindowStart(position,page.total);
      }
      viewerPhotos=position===undefined?viewerFilmstrip([],visible.map(x=>x.photo),tile):[];
    }
    if(viewer?.id!==photo.id){viewerMetadata=null;viewerMetadataError=false}
    if(!viewer||viewerSourceKey(viewer,0)!==viewerSourceKey(photo,0)){previewState='loading';previewError=''}
    viewerRequest++;viewer=photo;viewerTile=tile;viewerError='';zoom=1;viewerCenter={x:.5,y:.5};
    if(viewerBrowse&&viewerPosition>=0&&!direction){
      const current=viewerRequest;
      const start=viewerWindowStart(viewerPosition,viewerBrowse.total);
      if(!linkedViewerPhoto)stripStart=start;
      void loadStrip(stripStart,()=>void tick().then(()=>{
        if(viewerRequest===current&&stripElement)centerFilmstrip(tile.id,stripElement);
      }));
    }
    if(navigationControl)void tick().then(()=>{
      if(viewer?.id!==photo.id||document.activeElement!==document.body)return;
      (dialog?.querySelector<HTMLElement>(`${navigationControl}:enabled`)??dialog?.querySelector<HTMLElement>('.viewer-pan'))?.focus({preventScroll:true});
    });
    else void restoreViewerControlFocus();
  }
  function switchVariant(variant:BrowseVariant):void{
    if(viewerTile)open(photoVariant(viewerTile,variant),viewerTile);
  }
  function selectAlbum(id:string,manual:boolean,name=''){if(!leaveDraft())return;albumFilters=[];album=id;albumName=name;manualAlbum=manual;sort=manual?'album':'date';direction=manual?'asc':'desc';sidebarOpen=false;reset(true)}
  function clearFilters():void{
    places={country:'',city:'',placeName:''};
    clearTimeout(filterTimer);filterPending=false;
    query='';search='';nameFilter='';root='';storageFilter='';dirFilter='';format='';status='';dateFrom='';dateTo='';draftDateFrom='';draftDateTo='';dateError='';near=null;peopleFilters=[];albumFilters=[];album='';albumName='';manualAlbum=false;faceState='';tagFilters={any:[],all:[],exclude:[]};peopleMode='all';albumMode='all';if(sort==='album')sort='date';reset(true);
  }
  async function toggleFilters():Promise<void>{
    filtersOpen=!filtersOpen;
    await tick();
    if(filtersOpen)filtersPanel.querySelector<HTMLElement>('[aria-label="Close filters"]')?.focus();else document.querySelector<HTMLButtonElement>('[data-toggle-filters]')?.focus();
  }
  function queueFilters():void{
    cancelSelection(selectionChanged);
    clearTimeout(filterTimer);filterPending=true;
    filterTimer=setTimeout(()=>{filterPending=false;reset(true)},250);
  }
  function grouped(id:string){const retained=selected.get(id);selected=retained?new Map([[id,retained]]):new Map();reset(false)}
  function dragPicture(event:DragEvent,photo:BrowseItem){
    const ids=selected.has(photo.id)?[...selected.keys()]:[photo.id];
    event.dataTransfer?.setData('application/x-piclib-photo-ids',JSON.stringify(ids));
    if(event.dataTransfer)event.dataTransfer.effectAllowed='copy';
  }
  function settings():void{
    sidebarOpen=false;
    const node=document.querySelector<HTMLDetailsElement>('[data-library-settings]');
    if(node){node.open=true;node.querySelector('summary')?.focus()}
  }
  async function showTools(section='sources',workspace:'add'|'sources'|'repair'='add'):Promise<void>{
    if(!toolsOpen)toolsOpener=document.activeElement instanceof HTMLElement?document.activeElement:null;
    toolsOpen=true;toolSection=section;sidebarOpen=false;
    if(section==='sources')sourceWorkspace=workspace;
    await tick();
    const switcher=toolsPanel?.querySelector<HTMLDetailsElement>('.workflow-switcher');
    if(switcher)switcher.open=false;
    const target=toolsPanel?.querySelector<HTMLElement>(`[data-tool-section="${section}"]`);
    if(section==='sources'){const discovery=target?.querySelector<HTMLDetailsElement>('[data-discovery]');if(discovery)discovery.open=true}
    target?.scrollIntoView({block:'start'});
    (section==='tags'?target?.querySelector<HTMLInputElement>('[data-tag-search]')??target:target)?.focus();
  }
  async function continueIntake():Promise<void>{
    if(viewer){await closeViewer();if(viewer)return}
    intent=null;browserIntent=false;addFlow='copy';await showTools('sources');
  }
  async function migrateSelected():Promise<void>{
    addFlow='copy';
    await showTools('sources','add');
  }
  async function migrateRoot(rootId:string):Promise<void>{
    try{
      const next=new Map<string,BrowseItem>();
      for(let offset=0;offset<10000;offset+=200){
        const page=await client.library.browse(new URLSearchParams({root:rootId,storage:'unmanaged',at:String(offset),limit:'200',sort:'added',direction:'asc'}));
        for(const item of page.items)next.set(item.id,item);
        if(page.items.length<200||next.size>=page.total)break;
      }
      selected=next;
      addFlow='copy';
      await showTools('sources','add');
    }catch(cause){fail(cause)}
  }
  async function showRecovery():Promise<void>{
    addFlow='copy';await showTools('sources');
    for(const selector of ['[data-file-operations]','[data-import-recovery]']){
      const panel=toolsPanel?.querySelector<HTMLDetailsElement>(selector);if(panel)panel.open=true;
    }
    await tick();toolsPanel?.querySelector('[data-import-recovery]')?.scrollIntoView({block:'center'});
  }
  function closeTools():void{toolsOpen=false;if(dirty){dirty=false;reset(false,true)}if(toolsOpener?.isConnected&&toolsOpener.getClientRects().length)toolsOpener.focus();else searchInput?.focus()}
  function searchShortcut(event:KeyboardEvent):void{
    if(event.defaultPrevented)return;
    if(document.querySelector('.location-picker[open],.album-dialog[open],[data-photo-location][open]'))return;
    if(event.target instanceof Element&&event.target.closest('.location-picker'))return;
    const action=changeShortcut(event);
    if(action&&canReplay(action)){
      event.preventDefault();
      void replay(action);
      return;
    }
    if((event.metaKey||event.ctrlKey)&&event.key.toLowerCase()==='k'){
      const field=viewer?dialog?.querySelector<HTMLInputElement>('[data-viewer-search]'):searchInput;
      if(field){event.preventDefault();field.focus()}
    }
    if(event.key==='Escape'&&!viewer&&!intent&&!browserIntent&&!(event.target instanceof Element&&event.target.closest('[data-library-settings]'))){
      if(toolsOpen){event.preventDefault();closeTools()}
      else if(filtersOpen){event.preventDefault();filtersOpen=false;document.querySelector<HTMLButtonElement>('[data-toggle-filters]')?.focus()}
      else sidebarOpen=false;
    }
  }
  async function openPair(id:string,fileID:string,retry=false):Promise<void>{
    const request=++viewerRequest,active=client;
    viewerError='';
    try{
      const [p,files]=await Promise.all([active.library.photo(id),active.library.files(id)]);
      if(!mounted||request!==viewerRequest||client!==active)return;
      const file=files.files.find(x=>x.id===fileID&&x.status!=='retired');if(!file)throw Error('Requested photo has no active source instance');
      const tile=viewerTile&&(viewerTile.id===p.id||viewerTile.variants.some(variant=>variant.id===p.id))?viewerTile:null;
      const photo:BrowseItem={id:p.id,description:p.description,revision:p.revision,private:p.private,managed:tile?.managed??false,fileId:file.id,fileRevision:file.revision,rootId:file.rootId,path:file.path,status:file.status,format:file.format,width:file.width,height:file.height,date:'',camera:'',sourceRevision:file.sourceRevision,dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',place:'',coalesced:tile?.coalesced??false,variants:tile?.variants??[]};
      open(photo,tile??photo);
      if(retry&&viewer?.id===p.id&&viewer.fileId===file.id){previewError='';previewState='loading';previewNonce++}
    }catch(cause){if(mounted&&request===viewerRequest&&client===active){viewerError='Could not open the requested photo/source. The current photo has not changed. '+(cause instanceof Error?cause.message:String(cause));fail(cause)}}
  }
  function viewerKeyboard(event:KeyboardEvent):void{
    if(event.defaultPrevented||event.ctrlKey||event.metaKey||event.altKey||event.target instanceof Element&&event.target.closest('.viewer-inspector,input,textarea,select,[contenteditable]'))return;
    if(event.key==='ArrowLeft'){event.preventDefault();moveViewer(-1)}
    else if(event.key==='ArrowRight'){event.preventDefault();moveViewer(1)}
    else if(event.key==='+'||event.key==='='){event.preventDefault();if(previewState==='ready')zoom=Math.min(8,zoom*1.5)}
    else if(event.key==='-'){event.preventDefault();if(previewState==='ready')zoom=Math.max(.25,zoom/1.5)}
    else if(event.key==='0'){event.preventDefault();if(previewState==='ready')zoom=1}
    else if(event.key.toLowerCase()==='i'){
      event.preventDefault();
      if(infoOpen&&event.target instanceof Element&&event.target.closest('.inspector-resize')){
        dialog?.querySelector<HTMLButtonElement>('[data-viewer-info]')?.focus();
      }
      infoOpen=!infoOpen;
    }
  }
  function moveViewer(delta:ViewerDirection):void{
    if(!viewer)return;
    if(viewerBrowse){
      const scope=viewerBrowse,target=viewerTarget(delta);
      if(!canMoveViewer(delta))return;
      const start=target<stripStart+5||target>=stripStart+viewerWindowSize-5?viewerWindowStart(target,scope.total):stripStart;
      const request=viewerRequest;
      const move=()=>{
        const next=viewerAt(target);
        if(viewerRequest!==request||!next)return;
        open(next,next,delta,target);
        if(viewerPosition===target)stripStart=start;
      };
      if(viewerAt(target)){
        move();
        if(viewerPosition===target)void loadStrip(start,()=>{});
      }else if(stripLoading)pendingViewerMove={request,direction:delta};
      else void loadStrip(start,move);
      return;
    }
    const next=filmstrip[viewerIndex+delta];if(next)open(next,next,delta);
  }
  async function restoreViewerControlFocus():Promise<void>{
    await tick();
    if(dialog?.open&&document.activeElement===document.body)dialog.querySelector<HTMLButtonElement>('[data-close-viewer]')?.focus();
  }
  function previewLoaded(identity:string):void{
    if(previewIdentity!==identity)return;
    previewState='ready';
    void restoreViewerControlFocus();
  }
  function rotated(value:RotationDTO):void{
    if(!viewer||viewer.fileId!==value.fileId)return;
    const updated={...viewer,revision:value.photoRevision,fileRevision:value.fileRevision,sourceRevision:value.sourceRevision};
    if(viewer.sourceRevision!==value.sourceRevision){previewState='loading';previewError=''}
    viewer=updated;
    const refresh=(photo:BrowseItem)=>refreshVariantSource(photo,updated);
    if(viewerTile)viewerTile=refresh(viewerTile);
    viewerPhotos=viewerPhotos.map(refresh);
    selected=new Map([...selected].map(([id,photo])=>[id,refresh(photo)]));
    pages=Object.fromEntries(Object.entries(pages).map(([at,page])=>[at,{...page,items:page.items.map(refresh)}]));
    if(!metadataDirty)viewerEditsRevision++;
    reset(false);
    void restoreViewerControlFocus();
  }
  function viewerMetadataLoaded(data:MetadataResult):void{
    viewerMetadata=data;viewerMetadataError=false;
    if(viewer?.id===data.photoId&&BigInt(data.revision)>=BigInt(viewer.revision))viewer={...viewer,revision:data.revision,description:data.description};
    void restoreViewerControlFocus();
  }
  function viewerDescriptionLoaded({revision,caption}:{revision:string;caption:string}):void{
    if(!viewer||BigInt(revision)<BigInt(viewer.revision))return;
    if(revision===viewer.revision&&caption===viewer.description)return;
    if(!metadataDirty&&caption!==viewer.description)viewerEditsRevision++;
    viewer={...viewer,revision,description:caption};
  }
  function keyboard(event:KeyboardEvent):void{
    if(event.defaultPrevented)return;
    if(event.key==='Escape'&&selectionRequest){event.preventDefault();cancelSelection('Selection canceled.');return}
    if((event.metaKey||event.ctrlKey)&&!event.altKey&&event.key.toLowerCase()==='a'){
      event.preventDefault();if(!event.repeat)selectAll();return;
    }
    if(event.key==='ContextMenu'||event.shiftKey&&event.key==='F10'){
      const photo=at(focus),opener=photo?viewport.querySelector<HTMLElement>(`[data-photo-id="${CSS.escape(photo.id)}"]`):null;
      if(photo&&opener)contextKeyboard(event,photo,opener);
      return;
    }
    if(event.key==='Enter'){const p=at(focus);if(p){event.preventDefault();open(p)};return}
    if(event.key===' '){if(focus>=0){event.preventDefault();select(focus,{shiftKey:event.shiftKey,ctrlKey:true,metaKey:false})};return}
    let delta=0;
    if(event.key==='ArrowRight')delta=1;if(event.key==='ArrowLeft')delta=-1;
    if(event.key==='ArrowDown')delta=geometry.columns;if(event.key==='ArrowUp')delta=-geometry.columns;
    if(!delta)return;event.preventDefault();
    scrollDirection=Math.sign(delta);
    focus=Math.min(total-1,Math.max(0,(focus<0?0:focus)+delta));
    const target=Math.floor(focus/geometry.columns)*geometry.rowHeight;
    if(target<top||target+geometry.rowHeight>top+height){top=target;viewport.scrollTop=top}
    if(at(focus)||event.shiftKey&&anchor>=0)select(focus,{shiftKey:event.shiftKey,ctrlKey:event.ctrlKey,metaKey:event.metaKey});
  }
  async function loadIntent():Promise<void>{
    if(!desktop||!client.canEdit||!mounted)return;
    try{const next=await client.library.importIntent();if(mounted&&next.revision&&next.revision!==seenIntent){seenIntent=next.revision;intent=next}}
    catch(cause){fail(cause)}
  }
  const catalogRefresh=createRefresh(async()=>{
    if(mounted)await Promise.all([refreshRoots(),thumbnailSettingsReady?Promise.resolve():refreshThumbnailSettings(),loadIntent()]);
  },fail,100);
  async function refreshRoots():Promise<void>{
    if(refreshingRoots)return;
    refreshingRoots=true;
    try{
      const data=await client.library.roots();
      if(!mounted)return;
      const stamp=data.roots.map(r=>`${r.id}/${r.revision}/${r.active}`).sort().join(',');
      const nextActive=new Set(data.roots.filter(r=>r.active&&!r.forgotten).map(r=>r.id));
      const revoked=!!grantStamp&&[...activeRootIds].some(id=>!nextActive.has(id));
      const grantsChanged=!!grantStamp&&stamp!==grantStamp;
      if(revoked){
        const hadContext=!!viewer||selected.size>0;
        pool.clear();clearViewerBrowse();viewer=null;selected=new Map();anchor=-1;
        if(hadContext)message='A source folder was disconnected; the photo grid has been refreshed.';
      }
      activeRootIds=nextActive;grantStamp=stamp;roots=data.roots.filter(r=>!r.forgotten);if(root&&!roots.some(r=>r.id===root))root='';
      const deferHiddenGrid=!revoked&&!grantsChanged&&!client.session.smoke&&toolsOpen&&(toolSection==='organize'||toolSection==='duplicates'||toolSection==='sources');
      if((!revoked&&(refreshPages||awaiting))||deferHiddenGrid)dirty=true;
      else reset(false,!revoked&&!grantsChanged);
    }catch(cause){fail(cause)}
    finally{refreshingRoots=false}
  }
  async function refreshThumbnailSettings():Promise<void>{
    if(refreshingThumbnailSettings)return;
    refreshingThumbnailSettings=true;
    try{
      const settings=await client.library.thumbnailSettings();
      if(mounted){pool.setConcurrency(settings.fetchWorkers);thumbnailSettingsReady=true}
    }catch(cause){fail(cause)}
    finally{refreshingThumbnailSettings=false}
  }
  function drop(event:DragEvent):void{
    if(!event.dataTransfer?.types.includes('Files'))return;
    event.preventDefault();
    if(!client.canEdit)return;
    if(desktop){
      const files=Array.from(event.dataTransfer.files);
      if(files.length>200){error='An import intent is limited to 200 files. Nothing was imported.';return}
      if(files.length)intent={revision:'',names:files.map(file=>file.name),source:'native desktop drop'};
      else message='Native file drop opens an import intent. No files are read, authorized or imported.';
    }
    else browserIntent=true;
  }
  function scroll():void{
    const next=viewport.scrollTop;
    if(next!==top)scrollDirection=Math.sign(next-top);
    top=next;
  }
  $effect(()=>{readAhead;pages;updatePages()});
  $effect(()=>{
    for(const photo of [...Object.values(pages).flatMap(page=>page.items),...filmstrip]){
      if(thumbnailUnavailable(photo))pool.forget(key(photo));
    }
    const available=(indices:number[])=>indices.flatMap(index=>{const photo=at(index);return photo?.fileId&&!thumbnailUnavailable(photo)?[key(photo)]:[]});
    pool.want(
      thumbnailSettingsReady?[...(viewer?[...filmstrip,...bufferedThumbnails].filter(photo=>photo.fileId&&!thumbnailUnavailable(photo)).map(key):[]),...available(readAhead.foreground)]:[],
      thumbnailSettingsReady?available(readAhead.prefetch):[],
    );
  });
  $effect(()=>{revision;if(mounted)void catalogRefresh.request()});
  $effect(()=>{const request=requestedFile;if(mounted&&request)void openPair(request.photoId,request.fileId)});
  $effect(()=>{const value=query;untrack(()=>{if(search!==value)cancelSelection(selectionChanged)});clearTimeout(debounce);debounce=setTimeout(()=>{if(search!==value){search=value;reset(true)}},180)});
  $effect(()=>{if(viewer&&dialog&&!dialog.open)dialog.showModal()});
  $effect(()=>{if((intent||browserIntent)&&importDialog&&!importDialog.open)importDialog.showModal()});
  onMount(()=>{
    mounted=true;
    const observer=new ResizeObserver(entries=>{const box=entries[0]?.contentRect;if(box)void resize(box.width,box.height)});
    observer.observe(viewport);
    void catalogRefresh.request();reset(true);void loadTimeline(timelineParams()).catch(()=>{});
    if(desktop&&client.session.smoke)void checkProductionLibrary(client).catch(cause=>{
      fail(cause);
      void client.command('desktop/library-check-failure',{error:String(cause).slice(0,600)}).catch(fail);
    });
    return()=>{mounted=false;stripController?.abort();cancelSelection();observer.disconnect();catalogRefresh.dispose();clearTimeout(debounce);clearTimeout(filterTimer);for(const c of active.values())c.abort();pool.dispose()};
  });
</script>

<svelte:window bind:innerWidth={windowWidth} onkeydown={searchShortcut} onbeforeunload={event=>{if(viewer&&viewerDirty){event.preventDefault();event.returnValue=''}}} ondragover={event=>{if(event.dataTransfer?.types.includes('Files'))event.preventDefault()}} ondrop={drop}/>

{#snippet historyControls(compact=false)}
  {#if client.canEdit}
    <div class="catalog-history-controls" role="group" aria-label="Catalog undo and redo">
      {#each (['undo','redo'] as const) as action}
        {@const label=action==='undo'?'Undo':'Redo'}
        <button class="quiet" class:icon-button={compact} data-catalog-change={action} disabled={!canReplay(action)} aria-label={compact?label:undefined}
          aria-keyshortcuts={action==='undo'?'Meta+Z Control+Z':'Meta+Shift+Z Control+Shift+Z Control+Y'}
          title={historyBlocked?'Save or discard your draft first':stack?.[action]?`${label}: ${stack[action]}`:`Nothing to ${action}`}
          onclick={()=>void replay(action)}>{#if compact}<Icon name={action}/>{:else}{label}{/if}</button>
      {/each}
      {#if stackReadError}<button class="quiet" class:icon-button={compact} aria-label={compact?'Reload undo history':undefined} title={compact?'Reload undo history':undefined} disabled={changingHistory} onclick={()=>void loadStack()}>{#if compact}<Icon name="refresh"/>{:else}Reload undo history{/if}</button>{/if}
    </div>
  {/if}
{/snippet}

{#snippet historyFeedback()}
  {#if client.canEdit}
    {#if stackError || stackReadError}<p class="catalog-history-feedback" data-catalog-change-error role="alert">{stackError || stackReadError}</p>{/if}
    {#if stackNotice}<p class="catalog-history-feedback" data-catalog-change-result role="status">{stackNotice}</p>{/if}
  {/if}
{/snippet}

<div class="photo-app">
<header class="application-bar">
  <button class="quiet icon-button sidebar-toggle" title="Toggle library sidebar" aria-label="Toggle library sidebar" aria-expanded={sidebarOpen} onclick={()=>sidebarOpen=!sidebarOpen}><Icon name="menu"/></button>
  <h1 class="wordmark">piclib<span>.</span></h1>
  <label class="global-search search-field"><Icon name="search"/><span class="sr-only">Global search</span><input bind:this={searchInput} type="search" bind:value={query} maxlength="256" placeholder="Search photos, tags, filenames..." aria-keyshortcuts="Control+K Meta+K"/></label>
  {#if client.canEdit}<button class="primary" data-add-photos onclick={()=>void showTools('sources')}><Icon name="add"/>Add photos</button>{/if}
  {#if !viewer}{@render historyControls()}{/if}
  <button class="quiet icon-button" onclick={onsettings} data-open-settings aria-label="Settings" title="Settings"><Icon name="settings"/></button>
</header>
{#if !viewer}{@render historyFeedback()}{/if}
<div class="production-library" class:sidebar-open={sidebarOpen} style:--sidebar-width={`${visibleSidebarWidth}px`}>
  <aside id={sidebarId} class="library-sidebar" aria-label="Library"
    style:--sidebar-item-size={`${sidebarAppearance.size}px`} style:--sidebar-item-spacing={`${sidebarAppearance.spacing}px`}>
    <Albums bind:this={albumsPanel} {client} revision={revision+historyRevision} selected={[...selected.keys()]} active={album} filterAlbums={albumFilters.map(choice=>choice.id)} onselect={selectAlbum} onname={name=>albumName=name} onchanged={historyApplied} {onfailure}/>
    <SidebarLabels {client} {onfailure} revision={revision+historyRevision} filters={tagFilters} sort={labelSort} onsort={sort=>labelSort=sort} onchoose={toggleSidebarLabel}/>
    <SidebarPlaces {client} revision={revision+historyRevision} selection={places} onchange={value=>{places=value;reset(true)}}/>
    <SidebarSection title="People" bind:open={sidebarPeople}>
      {#if sidebarPeople}
        <CatalogFilter {client} {revision} kind="people" sidebar selected={peopleFilters} mode={peopleMode}
          onchange={choices=>{peopleFilters=choices;faceState='';reset(true)}} onmode={mode=>{peopleMode=mode;reset(true)}} {onfailure}/>
      {/if}
    </SidebarSection>
    <h2 class="sidebar-manage-heading">Manage</h2>
    <button class="sidebar-nav-row" data-open-tools onclick={()=>void showTools('sources','sources')}><Icon name="folder"/><span>Sources</span></button>
    <button class="sidebar-nav-row" data-open-duplicates onclick={()=>void showTools('duplicates')}><Icon name="copy"/><span>Duplicates</span></button>
    <button class="sidebar-nav-row" data-open-people onclick={()=>void showTools('people')}><Icon name="people"/><span>Manage people</span></button>
    {#if client.canEdit}<button class="sidebar-nav-row" data-open-activity onclick={onactivity}><Icon name="activity"/><span>Activity</span></button>{/if}
    <details class="sidebar-more"><summary class="sidebar-nav-row">More tools</summary>
      <button class="sidebar-nav-row" onclick={()=>void showTools('maps')}><Icon name="map"/><span>Map services</span></button>
      <button class="sidebar-nav-row" onclick={()=>void showTools('advanced')}><Icon name="tools"/><span>Advanced tools &amp; recovery</span></button>
      <button class="sidebar-nav-row" onclick={settings}><Icon name="user"/><span>Account &amp; connection</span></button>
      <button class="sidebar-nav-row" onclick={()=>void showTools('help')}><Icon name="help"/><span>Browsing help</span></button>
    </details>
  </aside>
  <div class="sidebar-resize">
    <ResizeDivider orientation="vertical" label="Resize library sidebar" controls={sidebarId}
      size={visibleSidebarWidth} min={164} max={maxSidebarWidth}
      onresize={value=>{if(compactSidebar)overlaySidebarWidth=value;else sidebarWidth=value}}/>
  </div>
  <div class="photo-workspace" class:filters-visible={filtersOpen}>
    <div id="photo-filters" class="browse-filters" bind:this={filtersPanel} hidden={!filtersOpen} role="region" aria-label="Photo filters">
    <div class="filter-heading"><h3>Filter photos</h3><button class="quiet icon-button" onclick={()=>void toggleFilters()} aria-label="Close filters" title="Close filters"><Icon name="close"/></button></div>
    <div class="filter-drawer-body">
    <p class="filter-explanation">Results update as you choose. Photos must match each filter you use.</p>
    <details data-filter-section="name" bind:open={filterSections.name}><summary>Name{#if nameFilter}<span>1</span>{/if}</summary>
    <label>Filename contains<input data-filter-name type="search" bind:value={nameFilter} maxlength="256" placeholder="Part of a filename" oninput={queueFilters}/></label></details>
    <details data-filter-section="dates" bind:open={filterSections.dates}><summary>Date taken{#if dateFrom||dateTo}<span>1</span>{/if}</summary>
    <div class="date-filter">
      <div class="date-filter-fields"><label>From<input data-date-from type="date" value={draftDateFrom} oninput={event=>{draftDateFrom=event.currentTarget.value;applyDates()}}/></label><label>Through<input data-date-to type="date" value={draftDateTo} oninput={event=>{draftDateTo=event.currentTarget.value;applyDates()}}/></label></div>
      <p class="filter-explanation">Includes both dates. Photos without a complete, confirmed date are excluded.</p>
      <details><summary>About dates</summary><p class="filter-explanation">Capture dates are compared in Universal Time (UTC), which may differ from your local calendar date.</p></details>
      {#if dateError}<p role="alert">{dateError}</p>{/if}
    </div></details>
    <details data-filter-section="location" bind:open={filterSections.location}><summary>Location{#if near}<span>1</span>{/if}</summary>
    {#if filtersOpen}<LocationFilter {client} value={near} onchange={value=>{near=value;queueFilters()}} onservices={()=>{filtersOpen=false;void showTools('maps')}} {onfailure}/>{/if}</details>
    <details data-filter-section="source" bind:open={filterSections.source}><summary>Source folders{#if root||storageFilter||activeDir}<span>{Number(!!root)+Number(!!storageFilter)+Number(!!activeDir)}</span>{/if}</summary>
    <label>Storage<select data-storage-filter value={storageFilter} onchange={event=>changeStorage(event.currentTarget.value as ''|'managed'|'unmanaged')}><option value="">All photos (managed &amp; unmanaged)</option><option value="managed">Managed only (M)</option><option value="unmanaged">Unmanaged only (U)</option></select></label>
    <label>Folder / area<select data-source-filter bind:value={root} onchange={event=>{root=event.currentTarget.value;changeFilters()}}><option value="">{storageFilter==='managed'?'All managed folders':storageFilter==='unmanaged'?'All linked folders (unmanaged)':'All source folders'}</option>{#if storageFilter===''}{#if managedRoots.length}<optgroup label="Managed folders">{#each managedRoots as r(r.id)}<option value={r.id} title={r.pathHint||r.name}>{r.name}{r.pathHint&&r.pathHint!==r.name?` — ${r.pathHint}`:''}</option>{/each}</optgroup>{/if}{#if unmanagedRoots.length}<optgroup label="Linked folders (unmanaged)">{#each unmanagedRoots as r(r.id)}<option value={r.id} title={r.pathHint||r.name}>{r.name}{r.pathHint&&r.pathHint!==r.name?` — ${r.pathHint}`:''}</option>{/each}</optgroup>{/if}{:else}{#each visibleRoots as r(r.id)}<option value={r.id} title={r.pathHint||r.name}>{r.name}{r.pathHint&&r.pathHint!==r.name?` — ${r.pathHint}`:''}</option>{/each}{/if}</select></label>
    <label>Directory / subfolder<input data-dir-filter type="search" bind:value={dirFilter} maxlength="512" placeholder="e.g. 2024/2024-06 or trips/italy" oninput={queueFilters}/></label>
    {#if dirChoices.length}<label>Saved directories<select data-dir-picker value={dirChoices.some(d=>d.key===activeDir)?activeDir:''} onchange={event=>{dirFilter=event.currentTarget.value;changeFilters()}}><option value="">{dirChoicesBusy?'Loading directories…':'Choose a saved directory…'}</option>{#each dirChoices as d(d.key)}<option value={d.key}>{d.key==='.'?'(root folder)':d.key} ({d.count.toLocaleString()})</option>{/each}</select></label>{/if}</details>
    <label class="checkbox-label matching-options"><input data-advanced-filters type="checkbox" checked={advancedFilters} onchange={event=>changeAdvanced(event.currentTarget.checked)}/> More matching options</label>
    {#if filtersOpen}
      <details data-filter-section="albums" bind:open={filterSections.albums}><summary>Albums{#if chosenAlbums.length}<span>{chosenAlbums.length}</span>{/if}</summary>
      <p class="filter-explanation">The sidebar uses this same selection. Choosing an album there replaces only your album choices.</p>
      <CatalogFilter {client} {revision} kind="albums" selected={chosenAlbums} mode={albumMode} advanced={advancedFilters} onchange={chooseAlbums} onmode={mode=>{albumMode=mode;reset(true)}} {onfailure}/></details>
      <details data-filter-section="people" bind:open={filterSections.people}><summary>People{#if peopleFilters.length}<span>{peopleFilters.length}</span>{/if}</summary>
      <CatalogFilter {client} {revision} kind="people" selected={peopleFilters} mode={peopleMode} advanced={advancedFilters} onchange={choices=>{peopleFilters=choices;faceState='';reset(true)}} onmode={mode=>{peopleMode=mode;reset(true)}} {onfailure}/>
      </details>
      <details data-filter-section="tags" bind:open={filterSections.tags}><summary>Filter by labels{#if Object.values(tagFilters).some(tags=>tags.length)}<span>{Object.values(tagFilters).flat().length}</span>{/if}</summary>
      <TagFiltersPanel {client} filters={tagFilters} active={filtersOpen} advanced={advancedFilters} onchange={filters=>{tagFilters=filters;reset(true)}} {onfailure}/>
      </details>
    {/if}
    {#if advancedFilters}
    <details data-filter-section="files" bind:open={filterSections.files}><summary>File details{#if format||status}<span>{Number(!!format)+Number(!!status)}</span>{/if}</summary>
    <label>Format<select data-format-filter bind:value={format} onchange={event=>{format=event.currentTarget.value;changeFilters()}}><option value="">All formats</option>{#each ['jpeg','orf','png','tiff'] as f}<option value={f}>{f.toUpperCase()}</option>{/each}</select></label>
    <label>File availability<select data-status-filter bind:value={status} onchange={event=>{status=event.currentTarget.value;changeFilters()}}><option value="">All states</option>{#each ['present','missing','revoked','unbacked'] as s}<option value={s}>{s}</option>{/each}</select></label>
    </details>
    {/if}
    </div>
    <footer class="filter-drawer-footer">
    {#if error}<p role="alert">Could not update photos: {error} <button data-retry-filter-results onclick={()=>{error='';reset(false,true)}}>Retry results</button></p>
    {:else}<p role="status">{awaiting||filterPending?'Updating results…':`${total.toLocaleString()} matching photos`}</p>{/if}
    <button data-clear-browse-filters disabled={!hasFilters} onclick={clearFilters}>Clear all filters</button>
    <button class="primary" data-show-filtered-photos onclick={()=>void toggleFilters()}>Show photos</button>
    </footer>
    </div>
    <div class="library-grid-stage" class:photos-above={photosAbove} class:photos-below={photosBelow} class:has-selection={selected.size>0}
      style:--grid-header-height={`${gridHeaderHeight}px`} style:--grid-actions-height={`${gridActionsHeight}px`}>
    <div class="library-grid-header" bind:offsetHeight={gridHeaderHeight}>
    <div class="workspace-heading"><div><div class="workspace-title"><h2 data-browse-scope title={scopeName}>{scopeName}</h2>{#if optionsAlbum}<button class="quiet icon-button" data-workspace-album-options aria-haspopup="dialog" aria-label="Album options" title="Album options" onclick={()=>albumsPanel.openOptions(optionsAlbum)}><Icon name="settings"/></button>{/if}</div><p>{total.toLocaleString()} matching photos<span class="search-scope"> · {album||albumFilters.length?'Filtered by albums':'All photos'}</span>{#if album} · <button class="scope-reset" onclick={()=>selectAlbum('',false)}>Leave album</button>{/if}</p></div>
      <div class="heading-actions"><button class="quiet" aria-expanded={filtersOpen} aria-controls="photo-filters" data-toggle-filters onclick={()=>void toggleFilters()}><Icon name="filter"/>Filters{filterCount?' · '+filterCount:''}</button><button class="quiet icon-button" onclick={()=>reset(false,true)} aria-label="Refresh photos" title="Refresh photos"><Icon name="refresh"/></button></div>
    </div>
    <div class="active-filters" aria-label="Active photo filters">
      {#if query}<button data-filter-chip="search" aria-label={'Remove search filter: '+query} onclick={()=>{query='';search='';reset(true)}}>Search: {query} ×</button>{/if}
      {#if nameFilter}<button data-filter-chip="name" aria-label={'Remove name filter: '+nameFilter} onclick={()=>{nameFilter='';reset(true)}}>Name: {nameFilter} ×</button>{/if}
      {#if root}<button data-filter-chip="source" aria-label={'Remove source filter: '+(roots.find(r=>r.id===root)?.name??'selected source')} onclick={()=>{root='';reset(true)}}>Source: {roots.find(r=>r.id===root)?.name??root} ×</button>{/if}
      {#if storageFilter}<button data-filter-chip="storage" aria-label={'Remove storage filter: '+storageFilter} onclick={()=>{storageFilter='';reset(true)}}>Storage: {storageFilter==='managed'?'Managed (M)':'Unmanaged (U)'} ×</button>{/if}
      {#if activeDir}<button data-filter-chip="dir" aria-label={'Remove directory filter: '+(activeDir==='.'?'Root folder':activeDir)} onclick={()=>{dirFilter='';reset(true)}}>Directory: {activeDir==='.'?'(root folder)':activeDir} ×</button>{/if}
      {#if format}<button data-filter-chip="format" aria-label={'Remove format filter: '+format.toUpperCase()} onclick={()=>{format='';reset(true)}}>{format.toUpperCase()} ×</button>{/if}
      {#if status}<button data-filter-chip="availability" aria-label={'Remove availability filter: '+status} onclick={()=>{status='';reset(true)}}>{status} ×</button>{/if}
      {#each ['any','all','exclude'] as mode}{#each tagFilters[mode as keyof TagFilters] as tag(tag.id)}<button aria-label={'Remove '+mode+' label filter '+tag.label} onclick={()=>{tagFilters={...tagFilters,[mode]:tagFilters[mode as keyof TagFilters].filter(row=>row.id!==tag.id)};reset(true)}}>{mode==='exclude'?'Without label':mode==='any'?'Any label':'Label'}: {tag.label} ×</button>{/each}{/each}
      {#if dateFrom||dateTo}<button data-filter-chip="date" aria-label="Remove date filter" onclick={()=>{dateFrom='';dateTo='';draftDateFrom='';draftDateTo='';dateError='';reset(true)}}>Time: {dateFrom||'Any start'} – {dateTo||'Any end'} ×</button>{/if}
      {#if near}<button data-filter-chip="location" aria-label="Remove location filter" onclick={()=>{near=null;reset(true)}}>Within {near.radiusKm} km of {near.label||`${near.latitude.toFixed(3)}, ${near.longitude.toFixed(3)}`} ×</button>{/if}
      {#if places.country}<button data-filter-chip="country" onclick={()=>{places={country:'',city:'',placeName:''};reset(true)}}>Country: {places.country} ×</button>{/if}
      {#if places.city}<button data-filter-chip="city" onclick={()=>{places={...places,city:'',placeName:''};reset(true)}}>City: {places.city} ×</button>{/if}
      {#if places.placeName}<button data-filter-chip="place" onclick={()=>{places={...places,placeName:''};reset(true)}}>Place: {places.placeName} ×</button>{/if}
      {#each albumFilters as choice(choice.id)}<button data-filter-chip="album" aria-label={'Remove album filter: '+choice.label} onclick={()=>chooseAlbums(albumFilters.filter(item=>item.id!==choice.id))}>Album ({albumMode==='all'?'all selected':'any selected'}): {choice.label} ×</button>{/each}
      {#if album}<button data-filter-chip="album" aria-label={'Remove album filter: '+albumName} onclick={()=>selectAlbum('',false)}>Album: {albumName||'Selected album'} ×</button>{/if}
      {#each peopleFilters as choice(choice.id)}<button data-filter-chip="people" aria-label={'Remove people filter: '+choice.label} onclick={()=>{peopleFilters=peopleFilters.filter(item=>item.id!==choice.id);reset(true)}}>Person ({peopleMode==='all'?'all selected':'any selected'}): {choice.label} ×</button>{/each}
      {#if faceState}<button data-filter-chip="people" aria-label="Remove face review filter" onclick={()=>{faceState='';reset(true)}}>Face review: {faceState} ×</button>{/if}
      {#if hasFilters}<button class="quiet clear-filters" data-clear-filters onclick={clearFilters}>Clear filters</button>{/if}
    </div>
    {#if awaiting}<p class="browse-status" role="status">Loading photos…</p>{/if}
    <div class="grid-toolbar browse-options">
      <label>Sort<select bind:value={sort} onchange={event=>{sort=event.currentTarget.value;changeFilters()}}><option value="added">Date added</option><option value="name">Filename</option><option value="date">Date taken</option>{#if manualAlbum}<option value="album">Album order</option>{/if}</select></label>
      <label>Order<select bind:value={direction} onchange={event=>{direction=event.currentTarget.value;changeFilters()}}><option value="asc">{sort==='name'?'A-Z first':'Oldest'}</option><option value="desc">{sort==='name'?'Z-A first':'Newest'}</option></select></label>
      <label class="thumbnail-size">Size<input aria-label="Thumbnail size" type="range" min="120" max="260" step="20" value={size} oninput={event=>void changeSize(Number(event.currentTarget.value))}/></label>
      <label class="checkbox-label"><input type="checkbox" bind:checked={fit}/> Fit photos</label>
      <DateRangeScrubber groups={timelineGroups} {dateFrom} {dateTo} onchange={applyScrubDateRange}/>
      {#if selectionProgress}
        <button class="quiet" data-cancel-selection onclick={()=>{cancelSelection('Selection canceled.');viewport.focus()}}>Cancel selection</button>
      {:else}
        <button class="quiet" data-select-all-matching disabled={!selectionReady} onclick={()=>{selectAll();viewport.focus()}}>Select all matching photos</button>
      {/if}
      <button class="quiet icon-button" onclick={()=>void showTools('help')} aria-label="Browsing help" title="Browsing help"><Icon name="help"/></button>
    </div>
    </div>
    <div class="library-feedback" hidden={!error&&!message&&!selectionProgress&&!retainedRefreshTimedOut}>
      {#if error}<p role="alert">{error} <button onclick={()=>{error='';reset(false,true);void refreshThumbnailSettings()}}>Retry library</button></p>{/if}
      {#if retainedRefreshTimedOut}
        <p role="status" data-photo-grid-timeout>Photo grid refresh timed out. The photos shown may be out of date.
          <button type="button" disabled={refreshPages!==null} onclick={()=>reset(false,true)}>Retry photo grid</button>
        </p>
      {/if}
      {#if message}<p role="status">{message} <button class="quiet" aria-label="Dismiss library status" onclick={()=>{message=''}}>Dismiss</button></p>{/if}
      {#if selectionProgress}<p role="status">Selecting photos… {selectionProgress.count.toLocaleString()} of {selectionProgress.total.toLocaleString()}</p>{/if}
    </div>
    <div id="photo-library-grid" class="grid-viewport" bind:this={viewport} tabindex="0" role="grid" aria-label="Photo library" aria-multiselectable="true" aria-keyshortcuts="Control+A Meta+A" aria-rowcount={Math.ceil(total/geometry.columns)} onkeydown={keyboard} onscroll={scroll}>
      <div class="grid-space" style:height={`${geometry.height}px`}>
        {#if total===0&&!awaiting}<div class="empty-grid"><h3>{hasFilters||album?'No matching photos':'Welcome to your photo library'}</h3><p>{hasFilters||album?'Try another search or remove a filter.':'Add a folder to find your photos. Scanning leaves files where they are.'}</p>{#if hasFilters}<button class="primary" data-empty-clear-filters onclick={clearFilters}>Clear filters</button>{:else if album}<button onclick={()=>selectAlbum('',false)}>Browse all photos</button>{:else if client.canEdit}<button class="primary" onclick={()=>void showTools('sources')}>Add photos</button>{/if}</div>{/if}
        {#each rows as row(row)}
          <div class="photo-row" role="row" style:top={`${row*geometry.rowHeight}px`} style:height={`${geometry.rowHeight}px`} style:grid-template-columns={`repeat(${geometry.columns},minmax(0,1fr))`}>
            {#each Array.from({length:Math.min(geometry.columns,total-row*geometry.columns)},(_,column)=>row*geometry.columns+column) as index(index)}
              {@const photo=at(index)}
              <div class="photo-cell" role="gridcell" aria-selected={photo?selected.has(photo.id):false}>
                {#if photo}
                  {@const thumbnail=image(photo)}
                  {@const displayTitle=photoDisplayTitle(photo)}
                  <button class="photo-button" data-photo-id={photo.id} title={(photo.description?`${photo.description}\n${photo.path}`:photo.path||'Photo '+photo.id)+'\n'+privacyLabel(photo)+(photo.fileId?'\n'+(photo.managed?'Managed storage':'Unmanaged (read-only reference)'):'')} draggable="true" ondragstart={event=>dragPicture(event,photo)} class:focused={focus===index} tabindex={focus===index?0:-1} onfocus={()=>focus=index} onclick={event=>select(index,event)} ondblclick={()=>open(photo)} oncontextmenu={event=>contextPointer(event,photo)} aria-keyshortcuts={client.canEdit?'Shift+F10':undefined} aria-label={`${photo.path||photo.description||'Photo '+photo.id}; ${photoType(photo)}; ${photo.status}; ${photo.managed?'managed':'unmanaged'}; ${privacyLabel(photo)}`}>
                    <span class="thumbnail" style:height={`${size}px`}>
                      {#if thumbnail?.url}<img src={thumbnail.url} alt={photo.path||'Photo '+photo.id} style:object-fit={fit?'contain':'cover'}/>{:else}<span>{thumbnail?.error||(!photo.fileId?'No source': 'Loading thumbnail…')}</span>{/if}
                    </span>
                    {#if privacyState(photo)!=='public'}<span class="photo-lock" data-photo-private={photo.id} title={privacyLabel(photo)} aria-hidden="true"><Icon name="lock"/></span>{/if}
                    <span class="photo-caption"><span class="photo-caption-row"><span class="photo-title" class:unnamed={displayTitle.unnamed}>{displayTitle.text}</span>{#if photo.fileId}<span class="photo-storage" class:managed={photo.managed} data-photo-managed={photo.managed?'managed':'unmanaged'} title={photo.managed?'Managed storage':'Unmanaged (read-only reference)'}>{photo.managed?'M':'U'}</span>{/if}<span class="photo-type">{photoType(photo)}</span></span>{#if photo.status!=='present'}<small>{photo.status}</small>{/if}</span>
                  </button>
                  {#if thumbnail?.error&&!thumbnailUnavailable(photo)}<button class="retry-image" onclick={()=>{if(thumbnail.error.includes('revision_conflict'))reset(false,true);pool.retry(key(photo))}}>Retry thumbnail</button>{/if}
                {:else}<span class="loading">{failures[Math.floor(index/browsePageSize)*browsePageSize]||'Loading library window…'}</span>{/if}
              </div>
            {/each}
          </div>
        {/each}
      </div>
    </div>
    <TimeScrubber
      groups={timelineGroups}
      {total}
      currentIndex={currentTopIndex}
      direction={direction==='asc'?'asc':'desc'}
      {sort}
      {dateFrom}
      {dateTo}
      onjump={jumpToTimelineIndex}
    />
    <div class="selection-actions" hidden={!selected.size} data-selection-count={selected.size} bind:offsetHeight={gridActionsHeight}>
      <strong role="status">{selected.size.toLocaleString()} selected</strong>
      <button class="quiet" onclick={()=>{const p=selected.values().next().value;if(p)open(p)}}><Icon name="image"/>Open selected</button>
      {#if client.isOwner}<button class="quiet privacy-action-private" data-selection-privacy="private" disabled={privacyBusy||viewerDirty} onclick={()=>void changePrivacy([...selected.values()],true)}><Icon name="lock"/>Make private</button><button class="quiet privacy-action-public" data-selection-privacy="public" disabled={privacyBusy||viewerDirty} onclick={()=>void changePrivacy([...selected.values()],false)}><Icon name="unlock"/>Make public</button>{/if}
      {#if client.canEdit}<button class="quiet" data-selection-tags onclick={()=>void showTools('tags')}><Icon name="tags"/>Edit labels</button>{/if}
      {#if client.canEdit&&[...selected.values()].some(p=>!p.managed&&!!p.fileId)}<button class="quiet" data-migrate-selected onclick={()=>void migrateSelected()}><Icon name="folder"/>Migrate to managed</button>{/if}
      <button class="quiet" onclick={()=>void showTools('organize')}><Icon name="organize"/>Organize</button>
      <button class="quiet" onclick={()=>void showTools('versions')}><Icon name="compare"/>Compare versions</button>
      <button class="quiet" data-clear-photo-selection onclick={()=>{if(leaveDraft()){cancelSelection();selected=new Map();anchor=-1}}}>Clear {selected.size.toLocaleString()} selected</button>
    </div>
    </div>
  </div>
</div>
</div>
{#snippet photoContext()}
  {#if contextMenu&&client.canEdit}{#key contextMenu}
    <PhotoContextMenu {client} {...contextMenu} revision={revision+historyRevision} sort={labelSort} onsort={sort=>labelSort=sort} disabled={privacyBusy||viewerDirty||contextLabelsBusy} labelsBlocked={contextLabelsBlocked} onlabel={changeContextLabel} onprivate={value=>{if(contextMenu)void changePrivacy(contextMenu.photos,value)}} onclose={closeContext}/>
  {/key}{/if}
{/snippet}
{#if !viewer}{@render photoContext()}{/if}
<div class="workflow-sheet" class:workflow-sheet-fullscreen={toolSection==='duplicates'} hidden={!toolsOpen} bind:this={toolsPanel} role="dialog" tabindex="-1" aria-modal="false" aria-labelledby="workflow-title" onkeydown={event=>{if(event.key==='Escape'&&!event.defaultPrevented&&!toolsPanel?.querySelector('dialog[open]')){event.preventDefault();closeTools()}}}>
  <div class="sheet-chrome">
  <header class="sheet-header"><div><p class="eyebrow">piclib · {toolSection==='sources'?'Sources & photos':'Library tools'}</p><h2 id="workflow-title">{{sources:sourceWorkspace==='repair'?'Repair a source':sourceWorkspace==='sources'?'Sources':'Add photos',tags:'Edit labels',organize:'Organize selected photos',duplicates:'Duplicates & related photos',people:'Manage people',maps:'Map services',versions:'Compare versions',advanced:'Advanced tools & recovery',help:'Browsing help'}[toolSection]}</h2></div><button class="quiet icon-button" data-close-tools onclick={closeTools} aria-label="Close tools" title="Close tools"><Icon name="close"/></button></header>
  <details class="workflow-switcher"><summary>Other tasks</summary><nav aria-label="Library tools">{#each [{id:'sources',label:'Add photos'},{id:'tags',label:'Edit labels'},{id:'organize',label:'Organize'},{id:'duplicates',label:'Duplicates'},{id:'people',label:'People'},{id:'maps',label:'Map services'},{id:'versions',label:'Compare versions'},{id:'advanced',label:'Advanced'}] as task}{#if task.id!=='tags'||client.canEdit}<button data-open-task={task.id} aria-pressed={toolSection===task.id} onclick={()=>void showTools(task.id)}>{task.label}</button>{/if}{/each}</nav></details>
  </div>
  <section data-tool-section="sources" hidden={toolSection!=='sources'} tabindex="-1">
    {#if client.canEdit}<Discovery {client} revision={revision+jobRevision} {desktop} active={toolsOpen&&toolSection==='sources'} bind:flow={addFlow} bind:workspace={sourceWorkspace} photos={selectedBackedPhotoIds} {onfailure} onchanged={refreshRoots} onmigrateroot={migrateRoot}/>
    {#if sourceWorkspace==='add'}<details class="workflow-import-help"><summary>Desktop drop &amp; import intent</summary>{#if desktop}<button onclick={()=>void client.library.chooseImportIntent().catch(fail)}>Choose files for import intent</button>{:else}<button onclick={()=>{browserIntent=true}}>About browser upload</button>{/if}</details>{/if}
    {:else}<p>Only owners and editors can add photos or run scans. Ask the owner to add a source.</p>{/if}
  </section>
  <section data-tool-section="tags" hidden={toolSection!=='tags'} tabindex="-1"><PhotoTags {client} photos={[...selected.values()].map(photo=>({id:photo.id,revision:photo.revision,label:photoFilename(photo)}))} revision={revision+historyRevision} bulk={true} active={toolsOpen&&toolSection==='tags'} blocked={changingHistory} ondirty={value=>bulkLabelsDirty=value} onchanged={historyApplied}/>{#if !selected.size}<p>Select photos in the grid to add or remove labels. Manage label names in Settings.</p>{/if}</section>
  <section data-tool-section="organize" hidden={toolSection!=='organize'} tabindex="-1"><h3>Organize selected photos</h3><p>Version grouping is a catalog decision, not duplicate cleanup. It preserves files and requires a conflict preview and separate confirmation.</p><OrganizationPreview {client} photos={selectedBackedPhotoIds} {onfailure} onrecovery={()=>void showRecovery()} oncompleted={()=>{dirty=false;reset(false,true)}}/>
    {#if client.canEdit}{#if !commentDirty}<GroupVersions {client} photos={[...selected.keys()]} selected={[...selected.values()]} {onfailure} onchanged={grouped}/>{:else}<p>Save or discard the comment draft before grouping pictures.</p>{/if}{/if}
  </section>
  <section data-tool-section="duplicates" hidden={toolSection!=='duplicates'} tabindex="-1"><DuplicateReview {client} active={toolsOpen&&toolSection==='duplicates'} {onfailure} selected={[...selected.values()]} onchanged={()=>reset(false)} onrecovery={()=>void showRecovery()} onversions={()=>{if(client.canEdit)void showTools('organize');else{const photo=selected.values().next().value;if(photo)open(photo)}}}/></section>
  <section data-tool-section="people" hidden={toolSection!=='people'} tabindex="-1">{#if toolsOpen&&toolSection==='people'}<PeopleView {client} {revision} selected={[...selected.values()]} photo={selected.values().next().value} onfilter={(id,state,name)=>{choosePerson(id,state,name);closeTools()}} onchanged={()=>reset(false)} {onfailure}/>{/if}</section>
  <section data-tool-section="maps" hidden={toolSection!=='maps'} tabindex="-1">{#if toolsOpen&&toolSection==='maps'}<MapServices {client} photo={selected.values().next().value} ontiles={()=>{}} onchanged={()=>reset(false)} {onfailure}/>{/if}</section>
  <section data-tool-section="versions" hidden={toolSection!=='versions'} tabindex="-1"><p>Compare representations and versions of a selected photo. Selection alone never groups separate pictures.</p>{#if toolsOpen&&toolSection==='versions'}{@const photo=selected.values().next().value}{#if photo}{#key photo.id}<Versions {client} photo={photo.id} {onfailure} onchanged={()=>reset(false)}/>{/key}<SourceDetails {client} photo={photo.id} {revision} {onfailure}/>{:else}<p>Select a photo in the grid first.</p>{/if}{/if}</section>
  <section data-tool-section="advanced" hidden={toolSection!=='advanced'} tabindex="-1"><h3>Advanced tools &amp; recovery</h3>
    <p>These tasks use separate previews and approvals. Opening this panel never starts a migration, export, backup, metadata write or recovery operation.</p>
    {#if !client.canEdit}<p>Your viewer role can inspect photos but cannot import or change files. Ask an owner or editor for file operations; backup and migration administration require the owner.</p>{/if}
    {#if client.canEdit}<button data-open-file-recovery onclick={()=>void showRecovery()}>Imports, uploads &amp; file recovery</button><button onclick={onactivity}>Open Activity &amp; job outcomes</button>{/if}
    {#if client.isOwner}<p>Portable migration validates normalized manifests, not Apple library schemas. Backups and portable exports have different privacy scopes and separate consent; neither silently changes originals. Restore/undo is conditional on unchanged files and catalog state.</p>{/if}
    {#if client.isOwner}<Migrations {client} {onfailure}/><Preservation {client} photos={[...selected.keys()]} {onfailure}/>{/if}
    {#if client.isOwner && selected.size}{@const syncPhoto=selected.values().next().value}{#if syncPhoto}{#key syncPhoto.id}<MetadataSync {client} photo={syncPhoto.id} initialFile={syncPhoto.fileId} {onfailure}/>{/key}{/if}{/if}
  </section>
  <section data-tool-section="help" hidden={toolSection!=='help'} tabindex="-1"><h3>Browsing help</h3><p>Browse one photo grid or open a single photo. Combine name, time, location radius, source, people, tags and albums in Filters. Normal filters require all selected values; advanced mode also offers OR groups. Date ranges use UTC for resolved capture dates; partial and unresolved dates retain their catalog precision. Click selects; Cmd/Ctrl-click toggles; Shift-click selects a range, even across unloaded pages. Use Select all matching photos or Cmd/Ctrl+A in the grid to replace your selection with all current results. Arrow keys navigate; Space toggles; Enter opens. Double-click opens the viewer. Closing the viewer preserves your grid position, selection and filters.</p><p>File availability reflects the last scan. Originals and ORF files are never rewritten by catalog edits; managed-file writes require separate review and approval.</p></section>
</div>
{#if viewer}
  <dialog class="photo-viewer production-viewer" class:overlaid={viewerOverlaid} style:--viewer-top-inset={`${viewerOverlaid?viewerChromeHeight:0}px`} bind:this={dialog} onclose={()=>{clearViewerBrowse();viewer=null;viewerTile=null}} oncancel={event=>{event.preventDefault();void closeViewer()}} onkeydown={viewerKeyboard} aria-label="Photo viewer" data-viewer-photo={viewer.id} data-viewer-file={viewer.fileId} data-preview-state={previewState}>
    {#snippet viewerHeader(rotation?:Snippet)}
    {@const state=viewer?privacyState(viewerTile??viewer):'public'}
    {@const privacyAction=state==='private'?'Make public':'Make private'}
    {@const viewerTitle=viewer?photoDisplayTitle(viewer):{text:'Photo',unnamed:false}}
    <header class="viewer-header">
      <div class="viewer-heading">
      <button class="quiet icon-button" onclick={closeViewer} data-close-viewer aria-label="Close viewer" title="Close viewer (Escape)"><Icon name="close"/></button>
      <h2 class:unnamed={viewerTitle.unnamed}>{viewerTitle.text}</h2>
      {#if viewer&&state!=='public'}<span class="viewer-privacy-state" title={privacyLabel(viewerTile??viewer)}><Icon name="lock"/><span class="sr-only">{privacyLabel(viewerTile??viewer)}</span></span>{/if}
      </div>
      <div class="viewer-controls" role="group" aria-label="Photo viewer controls">
        <button class="quiet icon-button" data-viewer-previous aria-label="Previous photo" title="Previous photo (Left arrow)" aria-keyshortcuts="ArrowLeft" disabled={!canMoveViewer(-1)} onclick={()=>moveViewer(-1)}><Icon name="previous"/></button><button class="quiet icon-button" data-viewer-next aria-label="Next photo" title="Next photo (Right arrow)" aria-keyshortcuts="ArrowRight" disabled={!canMoveViewer(1)} onclick={()=>moveViewer(1)}><Icon name="next"/></button>
        <button class="quiet icon-button" data-viewer-zoom="out" aria-label="Zoom out" title="Zoom out (-)" aria-keyshortcuts="-" disabled={previewState!=='ready'||zoom<=.25} onclick={()=>{zoom=Math.max(0.25,zoom/1.5)}}><Icon name="zoomOut"/></button><button class="quiet icon-button" data-viewer-zoom="in" aria-label="Zoom in" title="Zoom in (+)" aria-keyshortcuts="Plus" disabled={previewState!=='ready'||zoom>=8} onclick={()=>{zoom=Math.min(8,zoom*1.5)}}><Icon name="zoomIn"/></button><button class="quiet icon-button" data-viewer-zoom="fit" aria-label="Fit preview" title="Fit preview (0)" aria-keyshortcuts="0" disabled={previewState!=='ready'} onclick={()=>{zoom=1}}><Icon name="fit"/></button>
        {@render rotation?.()}
      </div>
      <label class="viewer-search search-field"><Icon name="search"/><span class="sr-only">Global search</span><input data-viewer-search type="search" bind:value={query} maxlength="256" placeholder="Search photos..."/></label>
      <div class="viewer-header-actions">
      {#if client.isOwner}<button class="quiet icon-button" data-viewer-privacy aria-label={privacyAction} class:privacy-action-private={state!=='private'} class:privacy-action-public={state==='private'} disabled={privacyBusy||viewerDirty} title={viewerDirty?`${privacyAction}: save or discard photo edits first`:`${privacyAction} (includes available JPEG/ORF variants)`} onclick={()=>{if(viewer)void changePrivacy([viewerTile??viewer],state!=='private')}}><Icon name={state==='private'?'unlock':'lock'}/></button>{/if}
      {@render historyControls(true)}
      <button class="quiet icon-button" title="Toggle photo information (I)" aria-label="Toggle photo information" aria-keyshortcuts="I" aria-expanded={infoOpen} aria-controls="photo-inspector" data-viewer-info onclick={()=>infoOpen=!infoOpen}><Icon name="info"/></button>
      </div>
    </header>
    {/snippet}
    <div class="viewer-chrome" bind:offsetHeight={viewerChromeHeight}>
    {#if viewer.fileId}
      {#key viewer.fileId}<ViewerRotation {client} file={viewer.fileId} sourceRevision={viewer.sourceRevision} photoRevision={viewer.revision} ready={previewState==='ready'} disabled={viewerDirty} onchanged={rotated} {onfailure} layout={viewerHeader}/>{/key}
    {:else}
      {@render viewerHeader()}
    {/if}
    {@render historyFeedback()}
    </div>
    <div class="viewer-body" class:inspector-open={infoOpen} style:--inspector-width={`${visibleInspectorWidth}px`}>
    <div class="viewer-visual">
    <div class="viewer-visual-feedback" bind:offsetHeight={viewerFeedbackHeight}>
    {#if viewerTile&&viewerTile.variants.length>1}<div class="viewer-variants" role="group" aria-label="Picture variants">{#each viewerTile.variants as variant(variant.fileId)}<button data-viewer-variant={variant.format} title={variant.path} aria-pressed={viewer.fileId===variant.fileId} onclick={()=>switchVariant(variant)}>{variant.format.toUpperCase()}</button>{/each}<small>Edits and downloads apply only to the selected variant.</small></div>{/if}
    {#if viewerError}<p role="alert">{viewerError}</p>{/if}
    {#if stripLoading}<span class="sr-only" role="status">Loading more photos…</span>{/if}
    {#if stripError}<p role="alert">{stripError} {#if !stripChanged}<button onclick={()=>retryStrip?.()}>Retry loading photos</button>{/if}</p>{/if}
    {#if privacyError}<p role="alert">{privacyError}</p>{/if}
    {#if privacyMessage}<p role="status">{privacyMessage}</p>{/if}
    </div>
    <div class="viewer-stage" class:overlaid={viewerOverlaid}
      style:--viewer-feedback-height={`${viewerFeedbackHeight}px`} style:--viewer-overview-inset={`${viewerOverlaid?stripHeight:0}px`}>
    <div class="viewer-fit-area">
    {#if viewer.fileId}
      {#key previewIdentity}
        {@const identity=previewIdentity}
        <ViewerViewport src={media(viewer,'preview')} alt={`Oriented preview of ${viewer.path}`} {zoom} ready={previewState==='ready'}
          getCenter={()=>viewerCenter} oncenter={point=>{if(previewIdentity===identity)viewerCenter=point}}
          onzoom={value=>zoom=value} onnavigate={moveViewer}
          onready={()=>previewLoaded(identity)}
          onerror={()=>{if(previewIdentity===identity){previewState='error';previewError='Preview unavailable: source may be missing, changed, revoked or unreadable. Refresh or rescan; no substitute original is served.'}}}>
          {#if previewState!=='ready'}<div class="viewer-placeholder">{#if previewState==='loading'}<p role="status">Loading this source preview…</p>{:else}<p role="alert">{previewError}</p><button data-retry-preview onclick={()=>{if(viewer)void openPair(viewer.id,viewer.fileId,true)}}>Retry preview</button>{/if}</div>{/if}
        </ViewerViewport>
      {/key}
    {:else}<div class="viewer-pan"><p>No cataloged source is available for this photo.</p></div>{/if}
    </div>
    <div class="filmstrip" role="group" aria-label="Viewer filmstrip" aria-busy={stripLoading} bind:this={stripElement} bind:clientWidth={stripWidth} bind:offsetHeight={stripHeight} onscroll={scrollFilmstrip}>{#each filmstrip as photo(photo.id)}<button data-viewer-thumbnail={photo.id} aria-label={'Open '+(photo.description||photo.path||'Photo')+'; '+privacyLabel(photo)} aria-pressed={viewerTile?.id===photo.id} aria-keyshortcuts={client.canEdit?'Shift+F10':undefined} onclick={()=>open(photo)} oncontextmenu={event=>contextPointer(event,photo)} onkeydown={event=>contextKeyboard(event,photo,event.currentTarget)}>{#if image(photo)?.url}<img src={image(photo)?.url} alt={photo.path} width="70" height="50"/>{/if}{#if privacyState(photo)!=='public'}<span class="photo-lock" data-photo-private={photo.id} title={privacyLabel(photo)} aria-hidden="true"><Icon name="lock"/></span>{/if}</button>{/each}</div>
    </div>
    </div>
    {#if infoOpen&&!compactSidebar}
      <div class="inspector-resize"><ResizeDivider orientation="vertical" label="Resize photo inspector"
        controls="photo-inspector" size={visibleInspectorWidth} min={260} max={maxInspectorWidth}
        reverse onresize={value=>inspectorWidth=value}/></div>
    {/if}
    <aside class="viewer-inspector" id="photo-inspector" aria-label="Photo inspector" hidden={!infoOpen}>
    <h3>About this photo</h3>
    <dl class="photo-overview" data-photo-overview>
      <dt>File</dt><dd>{viewer.path||'No source path recorded'}</dd>
      {#if viewerOtherPaths.length}
        <dt>Origin / other paths</dt>
        <dd data-photo-origin-paths>{#each viewerOtherPaths as other,i(other.id)}{#if i>0}<br/>{/if}{other.path}{#if other.status==='retired'} <small>(retired origin)</small>{:else if other.status!=='present'} <small>({other.status})</small>{/if}{/each}</dd>
      {/if}
      <dt>Captured</dt><dd>{viewerMetadata?viewerMetadata.dateUTC||viewerMetadata.date?.local||viewerMetadata.date?.original||'Unknown capture date':viewerMetadataError?'Photo information unavailable — open More details to retry':viewer.date||'Reading capture date…'}{#if viewerMetadata?.date} · {viewerMetadata.date.precision}{/if}{#if viewerMetadata?.assumedUTC} · assumed UTC{/if}</dd>
      <dt>Camera</dt><dd>{viewer.camera.trim()||'Camera not recorded'}</dd>
      <dt>Source</dt><dd>{viewer.format.toUpperCase()} · {viewer.width} × {viewer.height} · {viewer.status}</dd>
      {#if viewerMetadata?.rating!==null&&viewerMetadata?.rating!==undefined}<dt>Rating</dt><dd>{viewerMetadata.rating} / 5</dd>{/if}
    </dl>
    {#key `${viewer.id}:${client.principalId}:${client.accessRole}`}
      <PhotoLocationPicker {client} photo={viewer.id} metadata={viewerMetadata?.photoId===viewer.id?viewerMetadata:null}
        disabled={historyBlocked||changingHistory} onchanged={()=>{viewerEditsRevision++;historyApplied()}} {onfailure}/>
    {/key}
    {#if viewer.fileId}<a href={media(viewer,'original')} download target="_blank" rel="noreferrer"><Icon name="download"/>Download unchanged original</a>{/if}
    {#key viewer.id}
      <PhotoTags {client} photos={[{id:viewer.id,revision:viewer.revision,label:photoFilename(viewer)}]} revision={revision+historyRevision} blocked={changingHistory} ondirty={value=>viewLabelsDirty=value} onchanged={historyApplied} onfilter={tag=>{void closeViewer().then(()=>{if(!viewer)showLabel({id:tag.tagId,label:tag.label,revision:tag.revision})})}}/>
    {/key}
    {#key `${viewer.id}:${client.principalId}:${client.accessRole}`}
      <PhotoDescription {client} photo={viewer.id} revision={revision+historyRevision}
        blocked={replayBusy||restoreBusy||contextLabelsBusy} onbusy={value=>descriptionSaving=value} ondirty={value=>descriptionDirty=value}
        oncurrent={viewerDescriptionLoaded}
        onchange={historyApplied}/>
      <Comments {client} photo={viewer.id} photoRevision={viewer.revision} {onfailure} ondirty={value=>commentDirty=value}/>
    {/key}
    <details class="inspector-advanced" data-viewer-advanced><summary>More details &amp; editing</summary>
    <p>Versions, catalog corrections, source evidence and format links. Catalog edits do not write originals; file synchronization requires its own preview and approval.</p>
    <p>Viewer keyboard: left/right arrows navigate, +/− zoom, 0 fits the preview, I toggles Info, and Escape closes. Focus the zoomed preview and use Shift+arrow keys to pan; click the overview to move its viewport. Typing in inspector fields never navigates photos. The filmstrip loads more photos from the album or filter you opened; global search updates the library behind it.{#if client.isOwner} Right-click a photo or filmstrip thumbnail (or press Shift+F10) to change privacy. Both available JPEG/ORF variants change together; private photos show a lock and are visible only to the owner.{/if}</p>
    {#key viewer.id}
      <Versions {client} photo={viewer.id} {onfailure} revision={revision+historyRevision} onchanged={historyApplied} ondirty={value=>versionsDirty=value}/>
      {#key viewerEditsRevision}<MetadataEditor {client} photo={viewer.id} {onfailure} ondirty={value=>metadataDirty=value} onmetadata={viewerMetadataLoaded} onmetadataerror={()=>viewerMetadataError=true}/>{/key}
      <SourceDetails {client} photo={viewer.id} {revision} activeFile={viewer.fileId} onopen={(id,file)=>void openPair(id,file)} onfailure={onfailure}/>
      <PairPanel {client} photo={viewer.id} {revision} candidates={[viewer,...selected.values()]} onopen={(id,file)=>void openPair(id,file)} onfailure={onfailure}/>
    {/key}
    {#if client.isOwner}{#key viewer.fileId}<MetadataSync {client} photo={viewer.id} initialFile={viewer.fileId} {onfailure}/>{/key}{/if}
    </details>
    {#key viewer.id}
      <PhotoHistory {client} photo={viewer.id} photoRevision={viewer.revision} revision={revision+historyRevision}
        blocked={historyBlocked || changingHistory} onbusy={value=>restoreBusy=value} onrestore={historyApplied}/>
    {/key}
    </aside>
    </div>
    {@render photoContext()}
  </dialog>
{/if}
{#if intent||browserIntent}
  <dialog class="import-intent" bind:this={importDialog} onclose={()=>{intent=null;browserIntent=false}} oncancel={()=>{intent=null;browserIntent=false}} aria-label="Import intent">
    <h2>{browserIntent?'Explicit browser upload':'Native import intent'}</h2>
    <p>{browserIntent?'Browser drops cannot read server paths and do not upload automatically. Use Private browser staging in Copy into managed storage, then review and approve an import copy. Nothing was uploaded or imported by this drop.':'Files were named by the native chooser/drop only. No bytes were read, source grants created, scans started or files imported. Authorize the containing source root separately, then enter its relative file to inspect and approve a copy.'}</p>
    <button data-continue-intake onclick={()=>void continueIntake()}>Continue to copy setup</button>
    {#if intent}<p>{intent.source}</p><ul>{#each intent.names as name}<li>{name}</li>{/each}</ul>{/if}
    <button onclick={()=>{intent=null;browserIntent=false}}>Dismiss without importing</button>
  </dialog>
{/if}
