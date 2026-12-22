import {describe,it,expect} from 'vitest';
import {appendPhotoFilters,validDateRange,type PhotoFilters} from './browseFilters';
import {setTagMatch} from './tagSelection';

describe('unified grid filters',()=>{
  const filters:PhotoFilters={name:'DSC_',dir:'2024/2024-06',dateFrom:'2024-01-01',dateTo:'2024-12-31',near:{latitude:0,longitude:179.8,radiusKm:30,label:'Dateline'},albums:[{id:'a',label:'Family'},{id:'b',label:'Travel'}],albumMode:'all',people:[{id:'alice',label:'Alice'},{id:'bob',label:'Bob'}],peopleMode:'all'};
  it('combines all criteria without dropping existing search, source or tag filters',()=>{
    const parameters=new URLSearchParams({q:'holiday',root:'1',storage:'managed',tagAll:'2,3'});
    appendPhotoFilters(parameters,filters);
    expect(Object.fromEntries(parameters)).toEqual({q:'holiday',root:'1',storage:'managed',tagAll:'2,3',name:'DSC_',dir:'2024/2024-06',dateFrom:'2024-01-01',dateTo:'2024-12-31',near:'0,179.8,30',albumAll:'a,b',personAll:'alice,bob'});
  });
  it('supports independent advanced OR groups without changing other categories',()=>{
    const parameters=new URLSearchParams();
    appendPhotoFilters(parameters,{...filters,albumMode:'any',peopleMode:'all'});
    expect(parameters.get('albumAny')).toBe('a,b');
    expect(parameters.get('personAll')).toBe('alice,bob');
    expect(parameters.has('albumAll')).toBe(false);
    expect(parameters.get('near')).toBe('0,179.8,30');
  });
  it('does not send empty filters or map labels',()=>{
    const parameters=new URLSearchParams();
    appendPhotoFilters(parameters,{name:'',dateFrom:'',dateTo:'',near:null,albums:[],albumMode:'all',people:[],peopleMode:'all'});
    expect(parameters.toString()).toBe('');
  });
  it('switches selected tags between AND and OR without losing exclusions or identities',()=>{
    const first={id:'a',label:'Family',revision:'1'},second={id:'b',label:'Travel',revision:'2'},excluded={id:'c',label:'Hidden',revision:'3'};
    const any=setTagMatch({all:[first,second],any:[],exclude:[excluded]},'any');
    expect(any).toEqual({all:[],any:[first,second],exclude:[excluded]});
    expect(setTagMatch(any,'all')).toEqual({all:[first,second],any:[],exclude:[excluded]});
  });
  it.each([
    ['', '',true],['2024-02-29','2024-02-29',true],['','2024-12-31',true],
    ['2024-12-31','2024-01-01',false],['2023-02-29','',false],['0000-01-01','',false],['2024-1-2','',false],
  ])('validates inclusive calendar range %s through %s',(from,to,valid)=>{
    expect(validDateRange(from,to)).toBe(valid);
  });
});
