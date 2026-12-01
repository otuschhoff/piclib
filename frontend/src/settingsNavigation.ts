export const settingsTabs = [
  {id:'overview',label:'Overview'},
  {id:'storage',label:'Storage'},
  {id:'appearance',label:'Appearance'},
  {id:'drive',label:'Google Drive'},
  {id:'users',label:'Users & sessions'},
  {id:'tags',label:'Labels'},
  {id:'performance',label:'Performance'},
  {id:'server',label:'Server'},
] as const;

export type SettingsTab = typeof settingsTabs[number]['id'];

export function nextSettingsTab(current:SettingsTab,key:string):SettingsTab|null {
  const index=settingsTabs.findIndex(tab=>tab.id===current);
  if(key==='Home')return settingsTabs[0].id;
  if(key==='End')return settingsTabs[settingsTabs.length-1]!.id;
  if(key==='ArrowRight')return settingsTabs[(index+1)%settingsTabs.length]!.id;
  if(key==='ArrowLeft')return settingsTabs[(index+settingsTabs.length-1)%settingsTabs.length]!.id;
  return null;
}

export function statisticInteger(value:string):bigint {
  if(!/^(0|[1-9]\d*)$/.test(value)||value.length>19)throw new Error('Invalid statistics counter');
  const result=BigInt(value);
  if(result>9223372036854775807n)throw new Error('Statistics counter exceeds supported range');
  return result;
}

export function statisticCount(value:string):string {
  return statisticInteger(value).toLocaleString('en-US');
}

export function statisticBytes(value:string):string {
  const bytes=statisticInteger(value);
  const exact=bytes.toLocaleString('en-US')+' B';
  if(bytes<1024n)return exact;
  const units=['B','KiB','MiB','GiB','TiB','PiB','EiB'];
  let unit=0,divisor=1n;
  while(bytes>=divisor*1024n&&unit<units.length-1){divisor*=1024n;unit++}
  const hundredths=bytes*100n/divisor;
  return `${exact} (${hundredths/100n}.${String(hundredths%100n).padStart(2,'0')} ${units[unit]})`;
}
