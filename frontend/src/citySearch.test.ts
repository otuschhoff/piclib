import {describe,expect,it} from 'vitest';
import {parseCityIndex,searchCities} from './citySearch';
import cityIndex from './cityIndex.tsv?raw';
import naturalEarth from './worldData.json';
import {searchWorld} from './worldMap';

describe('offline city search',()=>{
  const cities=parseCityIndex(cityIndex);

  it('finds a city missing from Natural Earth',()=>{
    expect(searchWorld(naturalEarth.places,'Ludwigsburg')).toEqual([]);
    expect(searchCities(cities,'Ludwigsburg, Germany')[0]).toMatchObject({
      label:'Ludwigsburg, Germany',latitude:48.89731,longitude:9.19161,
    });
  });

  it('ranks exact and accent-insensitive results ahead of prefixes',()=>{
    const example=parseCityIndex('Málaga Centro\tMalaga Centro\tES\t36.7\t-4.4\nMálaga\tMalaga\tES\t36.7\t-4.4');
    expect(searchCities(example,'malaga').map(city=>city.label)).toEqual(['Málaga, Spain','Málaga Centro, Spain']);
    expect(searchCities(example,'   ')).toEqual([]);
    expect(searchCities(example,'malaga France')).toEqual([]);
  });

  it('rejects invalid coordinates',()=>{
    expect(()=>parseCityIndex('Example\t\tDE\t100\t0')).toThrow('Invalid offline city index');
  });
});
