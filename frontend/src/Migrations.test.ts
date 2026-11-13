import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import Migrations from './Migrations.svelte';
import {parseMigrationAdaptersDTO,parseMigrationDTO} from './contracts';
describe('normalized migration boundary',()=>{
  it('does not advertise unverified Apple compatibility or silent recovery',()=>{
    const body=render(Migrations,{props:{client:new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure:()=>{}}}).body;
    for(const text of ['Apple adapters blocked','unsupported pending','No file-only fallback','expected SHA-256','Preview does not copy','write approval'])expect(body).toContain(text);
  });
  it('requires string identity/revision surfaces and explicit unsupported adapters',()=>{
    expect(parseMigrationAdaptersDTO({normalizedFormat:'piclib-normalized-v1',appleSupported:false,reason:'unverified'}).appleSupported).toBe(false);
    expect(()=>parseMigrationDTO({id:42})).toThrow();
  });
});
