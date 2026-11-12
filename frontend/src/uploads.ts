import {sha256} from '@noble/hashes/sha2.js';
export const chunkBytes=8*1024*1024;
export async function fileSHA256(file:File,progress:(bytes:number)=>void):Promise<string>{
  const hash=sha256.create();
  for(let offset=0;offset<file.size;offset+=chunkBytes){
    hash.update(new Uint8Array(await file.slice(offset,offset+chunkBytes).arrayBuffer()));
    progress(Math.min(offset+chunkBytes,file.size));
  }
  return Array.from(hash.digest(),value=>value.toString(16).padStart(2,'0')).join('');
}
export async function chunkSHA256(chunk:Blob):Promise<string>{
  const hash=sha256(new Uint8Array(await chunk.arrayBuffer()));
  return Array.from(hash,value=>value.toString(16).padStart(2,'0')).join('');
}
