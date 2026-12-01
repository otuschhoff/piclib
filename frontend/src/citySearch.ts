import {normalizePlace, validCenter, type PlaceChoice} from './worldMap';

type City = PlaceChoice & {names:string[]; searchable:string};

export function parseCityIndex(data:string):City[]{
  const countries=new Intl.DisplayNames(['en'],{type:'region'});
  return data.trimEnd().split('\n').map(line=>{
    const [city,ascii='',code,lat,lon]=line.split('\t');
    const latitude=Number(lat),longitude=Number(lon);
    if(!city||!code||!lat||!lon||!validCenter(latitude,longitude))throw Error('Invalid offline city index');
    const label=`${city}, ${countries.of(code)??code}`;
    return {label,latitude,longitude,names:[city,ascii].filter(Boolean).map(normalizePlace),
      searchable:normalizePlace(`${label} ${ascii} ${code}`)};
  });
}

export function searchCities(cities:City[],query:string):PlaceChoice[]{
  const text=normalizePlace(query).trim().replace(/[\s,]+/g,' ');
  if(!text)return [];
  const [first='',...rest]=text.split(' ');
  const ranked:[City[],City[],City[]]=[[],[],[]];
  for(const city of cities){
    if(!city.searchable.includes(first)||!rest.every(word=>city.searchable.includes(word)))continue;
    const rank=city.names.includes(text)||normalizePlace(city.label).replace(/,/g,'')===text?0:
      city.names.some(name=>name.startsWith(first))?1:2;
    if(ranked[rank].length<8)ranked[rank].push(city);
  }
  return ranked.flat().slice(0,8);
}
