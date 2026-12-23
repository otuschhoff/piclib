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
  // Preserves exact byte count alongside binary unit for accounting audits and tests.
  const bytes=statisticInteger(value);
  const exact=bytes.toLocaleString('en-US')+' B';
  if(bytes<1024n)return exact;
  const units=['B','KiB','MiB','GiB','TiB','PiB','EiB'];
  let unit=0,divisor=1n;
  while(bytes>=divisor*1024n&&unit<units.length-1){divisor*=1024n;unit++}
  const hundredths=bytes*100n/divisor;
  return `${exact} (${hundredths/100n}.${String(hundredths%100n).padStart(2,'0')} ${units[unit]})`;
}

export function statisticBytesCompact(value:string):string {
  const bytes=statisticInteger(value);
  if(bytes<1024n)return bytes.toLocaleString('en-US')+' B';
  const units=['B','KiB','MiB','GiB','TiB','PiB','EiB'];
  let unit=0,divisor=1n;
  while(bytes>=divisor*1024n&&unit<units.length-1){divisor*=1024n;unit++}
  const hundredths=bytes*100n/divisor;
  return `${hundredths/100n}.${String(hundredths%100n).padStart(2,'0')} ${units[unit]}`;
}

export const durationPresets = [
  {label:'1 hour',seconds:'3600'},
  {label:'24 hours',seconds:'86400'},
  {label:'7 days',seconds:'604800'},
  {label:'30 days',seconds:'2592000'},
  {label:'90 days',seconds:'7776000'},
] as const;

export function formatSecondsHuman(raw:string|number|undefined):string {
  const n=Number(raw);
  if(!Number.isFinite(n)||n<=0)return '';
  if(n%86400===0){const d=n/86400;return d===1?'1 day':`${d} days`}
  if(n%3600===0){const h=n/3600;return h===1?'1 hour':`${h} hours`}
  if(n%60===0){const m=n/60;return m===1?'1 minute':`${m} minutes`}
  return `${n.toLocaleString('en-US')} s`;
}
