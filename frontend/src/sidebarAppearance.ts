export const sidebarItemSizes=[{value:26,label:'Small'},{value:32,label:'Medium'},{value:44,label:'Large'}] as const;
export const sidebarItemSpacings=[{value:0,label:'Tight'},{value:2,label:'Standard'},{value:6,label:'Roomy'}] as const;

export type SidebarAppearance={
  size:typeof sidebarItemSizes[number]['value'];
  spacing:typeof sidebarItemSpacings[number]['value'];
};
export const defaultSidebarAppearance:SidebarAppearance={size:32,spacing:2};
export const sidebarAppearanceKey='piclib-sidebar-appearance';

export function readSidebarAppearance(raw:string|null):SidebarAppearance {
  if(raw===null)return defaultSidebarAppearance;
  const [size,spacing]=raw.split(':');
  const sizeOption=sidebarItemSizes.find(option=>String(option.value)===size);
  const spacingOption=sidebarItemSpacings.find(option=>String(option.value)===spacing);
  if(!sizeOption||!spacingOption||raw!==`${sizeOption.value}:${spacingOption.value}`)throw Error('Invalid sidebar appearance');
  return {size:sizeOption.value,spacing:spacingOption.value};
}

export function parseDesktopSidebarAppearance(raw:unknown):SidebarAppearance {
  if(typeof raw!=='object'||raw===null||!('size' in raw)||!('spacing' in raw))throw Error('Invalid desktop sidebar appearance');
  if(typeof raw.size!=='number'||typeof raw.spacing!=='number')throw Error('Invalid desktop sidebar appearance');
  return readSidebarAppearance(`${raw.size}:${raw.spacing}`);
}
