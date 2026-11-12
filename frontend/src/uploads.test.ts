import {describe,it,expect} from 'vitest';
import {chunkBytes,fileSHA256,chunkSHA256} from './uploads';
describe('bounded browser upload hashes',()=>{
  it('hashes full files incrementally across chunk boundaries',async()=>{
    const bytes=new Uint8Array(chunkBytes+19).fill(42),file=new File([bytes],'synthetic.jpg');
    const progress:number[]=[];
    const expected=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',bytes)),value=>value.toString(16).padStart(2,'0')).join('');
    expect(await fileSHA256(file,n=>progress.push(n))).toBe(expected);
    expect(progress).toEqual([chunkBytes,bytes.length]);
  });
  it('matches standard empty and small chunk hashes',async()=>{
    expect(await chunkSHA256(new Blob(['abc']))).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
    expect(await fileSHA256(new File([],'empty.jpg'),()=>{})).toBe('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855');
  });
});
