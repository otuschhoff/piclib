export const libraryViews=['Grid','Timeline','List','Map','People','Folders','Compare'] as const;
export type LibraryView=typeof libraryViews[number];
export interface BrowsePosition {context:string;index:number;fraction:number;sort:string;direction:string}

export function browseContext(parameters:URLSearchParams):string{
  const context=new URLSearchParams(parameters);
  for(const key of ['revision','at','limit','sort','direction'])context.delete(key);
  context.sort();
  return context.toString();
}

export function restorePosition(position:BrowsePosition|undefined,context:string):BrowsePosition|undefined{
  return position?.context===context?position:undefined;
}
