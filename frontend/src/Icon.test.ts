import {render} from 'svelte/server';
import {describe,expect,it} from 'vitest';
import Icon from './Icon.svelte';
import {iconPaths,type IconName} from './icons';

describe('shared interface symbols',()=>{
  it.each(Object.keys(iconPaths) as IconName[])('renders %s as a decorative, non-focusable vector',name=>{
    const body=render(Icon,{props:{name}}).body;
    expect(body).toContain(`data-icon="${name}"`);
    expect(body).toContain('aria-hidden="true"');
    expect(body).toContain('focusable="false"');
    expect(body).toContain('viewBox="0 0 24 24"');
    expect(body).toContain('stroke="currentColor"');
    expect(body).toContain(`<path d="${iconPaths[name]}"`);
    expect(body).not.toContain('tabindex');
    expect(body).not.toContain('<title');
  });
});
