import type {BrowseItem,BrowseVariant} from './contracts';

export function photoFilename(photo:Pick<BrowseVariant,'path'>):string{
  const name=photo.path.split('/').pop()||'Untitled',dot=name.lastIndexOf('.');
  return dot>0?name.slice(0,dot):name;
}

export function photoType(photo:Pick<BrowseItem,'coalesced'|'format'>):string{
  return photo.coalesced?'JPEG+ORF':photo.format.toUpperCase();
}

export function photoVariant(tile:BrowseItem,variant:BrowseVariant):BrowseItem{
  return {...variant,coalesced:tile.coalesced,variants:tile.variants};
}

export function viewedVariant(tile:BrowseItem,active:BrowseVariant):BrowseItem|undefined{
  if(tile.id===active.id)return tile;
  const variant=tile.variants.find(item=>item.id===active.id);
  return variant?photoVariant(tile,variant):undefined;
}

export function refreshVariantSource(tile:BrowseItem,updated:BrowseVariant):BrowseItem{
  const refresh=(photo:BrowseVariant)=>photo.fileId===updated.fileId?{...photo,revision:updated.revision,fileRevision:updated.fileRevision,sourceRevision:updated.sourceRevision}:photo;
  return {...refresh(tile),coalesced:tile.coalesced,variants:tile.variants.map(refresh)};
}

export function refreshViewerTile(tile:BrowseItem,refreshed:BrowseItem):BrowseItem{
  if(tile.id===refreshed.id)return refreshed;
  const canonical=viewedVariant(refreshed,tile);
  return canonical?{...canonical,coalesced:tile.coalesced}:{...tile,coalesced:false,variants:[]};
}
