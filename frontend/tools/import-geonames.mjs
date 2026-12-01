// Usage: unzip -p cities15000.zip cities15000.txt | node frontend/tools/import-geonames.mjs > frontend/src/cityIndex.tsv
import {createInterface} from 'node:readline';

const cities=[];
for await(const line of createInterface({input:process.stdin})){
  const [id,name,ascii,,lat,lon,,,country,,,,,,population]=line.split('\t');
  if(!/^\d+$/.test(id)||!/^[A-Z]{2}$/.test(country)||!name||!lat||!lon)throw Error(`Invalid GeoNames record: ${id}`);
  cities.push({id:Number(id),population:Number(population),row:[name,ascii===name?'':ascii,country,lat,lon].join('\t')});
}
if(cities.length<20000)throw Error('Incomplete GeoNames cities15000 extract');
cities.sort((a,b)=>b.population-a.population||a.id-b.id);
console.log(cities.map(city=>city.row).join('\n'));
