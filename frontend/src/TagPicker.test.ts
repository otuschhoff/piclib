import {describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import Picker from './TagPicker.svelte';

describe('bounded accessible tag picker',()=>{
  it('renders explicit stable identities, escaped labels and keyboard-native controls',()=>{
    const body=render(Picker,{props:{tags:[{id:'19',label:'<script>flat/label</script>',revision:'3'}],query:'draft',loading:false,error:'',page:0,more:true,onsearch:vi.fn(),onprevious:vi.fn(),onnext:vi.fn(),onchoose:vi.fn()}}).body;
    expect(body).toContain('data-tag-choice="19"');expect(body).toContain('&lt;script>flat/label&lt;/script>');
    expect(body).not.toContain('<script>flat');
    expect(body).toContain('Find a tag');expect(body).toContain('Previous tags');expect(body).toContain('Next tags');
    expect(body).toContain('value="draft"');
  });
  it('reports read failures explicitly without implying an empty successful result',()=>{
    const body=render(Picker,{props:{tags:[],query:'draft',loading:false,error:'Read unavailable',page:0,more:false,onsearch:vi.fn(),onprevious:vi.fn(),onnext:vi.fn(),onchoose:vi.fn()}}).body;
    expect(body).toContain('role="alert"');expect(body).not.toContain('No matching tags');
  });
});
