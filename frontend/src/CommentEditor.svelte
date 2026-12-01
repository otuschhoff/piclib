<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import {baseKeymap,lift,setBlockType,toggleMark,wrapIn} from 'prosemirror-commands';
  import {history,redo,undo} from 'prosemirror-history';
  import {keymap} from 'prosemirror-keymap';
  import {defaultMarkdownParser,defaultMarkdownSerializer,schema} from 'prosemirror-markdown';
  import {liftListItem,splitListItem,wrapInList} from 'prosemirror-schema-list';
  import {EditorState,type Command} from 'prosemirror-state';
  import {EditorView} from 'prosemirror-view';
  import Icon from './Icon.svelte';
  import type {IconName} from './icons';
  import 'prosemirror-view/style/prosemirror.css';

  let {source,onchange,disabled=false,label='Comment'}:{source:string;onchange:(source:string)=>void;disabled?:boolean;label?:string}=$props();
  let mount:HTMLDivElement,view:EditorView|undefined;
  let showSource=$state(false),stamp=$state(0);
  let loaded='';
  const {strong,em,code}=schema.marks;
  const {paragraph,heading,bullet_list,ordered_list,list_item,blockquote,code_block}=schema.nodes;
  const marks=[
    {label:'Bold',mark:strong,icon:'bold'},{label:'Italic',mark:em,icon:'italic'},{label:'Inline code',mark:code,icon:'inlineCode'},
  ] satisfies {label:string;mark:typeof strong;icon:IconName}[];
  const blockGroups=[
    [
      {label:'Paragraph',icon:'paragraph',run:setBlockType(paragraph)},
      {label:'Heading',icon:'heading',run:setBlockType(heading,{level:3})},
      {label:'Quote',icon:'quote',run:wrapIn(blockquote)},
      {label:'Code block',icon:'codeBlock',run:setBlockType(code_block)},
    ],[
      {label:'Bulleted list',icon:'list',run:wrapInList(bullet_list)},
      {label:'Numbered list',icon:'numberedList',run:wrapInList(ordered_list)},
      {label:'Outdent',icon:'outdent',run:(state,dispatch)=>liftListItem(list_item)(state,dispatch)||lift(state,dispatch)},
    ],
  ] satisfies {label:string;icon:IconName;run:Command}[][];
  function editorState(text:string):EditorState{
    return EditorState.create({doc:defaultMarkdownParser.parse(text),plugins:[
      history(),keymap({'Mod-z':undo,'Mod-Shift-z':redo,'Mod-y':redo,'Mod-b':toggleMark(strong),'Mod-i':toggleMark(em),Enter:splitListItem(list_item)}),
      keymap(baseKeymap),
    ]});
  }
  function pressed(mark:typeof strong):boolean{
    void stamp;
    if(!view)return false;
    const {doc,selection,storedMarks}=view.state;
    return selection.empty?!!mark.isInSet(storedMarks??selection.$from.marks()):doc.rangeHasMark(selection.from,selection.to,mark);
  }
  function run(command:Command):void{
    if(!view||disabled)return;
    command(view.state,view.dispatch,view);
    view.focus();
  }
  $effect(()=>{
    const text=source;
    untrack(()=>{if(view&&text!==loaded){loaded=text;view.updateState(editorState(text));stamp++}});
  });
  $effect(()=>{
    const editable=!disabled&&!showSource;
    view?.setProps({editable:()=>editable});
  });
  onMount(()=>{
    if(!mount)return;
    loaded=source;
    const editor=new EditorView(mount,{
      state:editorState(loaded),
      editable:()=>!disabled&&!showSource,
      attributes:{role:'textbox','aria-label':`${label} visual editor`,'aria-multiline':'true'},
      nodeViews:{
        // Keep image syntax in Markdown without creating an image or issuing a request.
        image(node,editor){
          const dom=editor.dom.ownerDocument.createElement('span');
          dom.textContent=`[Image blocked: ${node.attrs.alt??''}]`;
          return {dom};
        },
      },
      handleDOMEvents:{
        paste(editor,event){
          event.preventDefault();
          const text=event.clipboardData?.getData('text/plain');
          if(text)editor.pasteText(text);
          return true;
        },
        drop(_editor,event){event.preventDefault();return true},
        click(_editor,event){
          if(event.target instanceof Element&&event.target.closest('a')){event.preventDefault();return true}
          return false;
        },
      },
      dispatchTransaction(transaction){
        editor.updateState(editor.state.apply(transaction));
        stamp++;
        if(transaction.docChanged){
          loaded=defaultMarkdownSerializer.serialize(editor.state.doc);
          onchange(loaded);
        }
      },
    });
    view=editor;
    stamp++;
    return ()=>{view=undefined;editor.destroy()};
  });
</script>

<div class="comment-editor" style:--editor-placeholder={label==='Comment'?'"Write a comment..."':'"Write a description..."'}>
  <div class="editor-toolbar">
    <div class="editor-modes" role="group" aria-label={`${label} editing mode`}>
      <button type="button" aria-pressed={!showSource} onclick={()=>showSource=false}>Visual</button>
      <button data-comment-source={label==='Comment'?true:undefined} data-description-source={label==='Description'?true:undefined}
        type="button" aria-label="Markdown source" title="Markdown source"
        aria-pressed={showSource} onclick={()=>showSource=true}>Source</button>
    </div>
    {#if !showSource}
      <div class="format-tools" role="group" aria-label={`${label} formatting`}>
        <div class="tool-group">
          {#each marks as {label,mark,icon}}
            <button type="button" {disabled} aria-label={label} title={label} aria-pressed={pressed(mark)}
              onmousedown={event=>event.preventDefault()} onclick={()=>run(toggleMark(mark))}><Icon name={icon}/></button>
          {/each}
        </div>
        {#each blockGroups as group}
          <div class="tool-group">
            {#each group as {label,icon,run:command}}
              <button type="button" {disabled} aria-label={label} title={label}
                onmousedown={event=>event.preventDefault()} onclick={()=>run(command)}><Icon name={icon}/></button>
            {/each}
          </div>
        {/each}
      </div>
    {/if}
  </div>
  <div class="visual" class:empty={!source} hidden={showSource} bind:this={mount}></div>
  {#if showSource}
    <label><span class="sr-only">{label} source</span>
      <textarea value={source} oninput={event=>onchange(event.currentTarget.value)}
        {disabled} rows="6" spellcheck="false" placeholder={`Write ${label==='Comment'?'a comment':'a description'} in Markdown...`}></textarea>
    </label>
  {/if}
</div>

<style>
  .comment-editor { border:1px solid var(--line);border-radius:6px }
  .comment-editor:focus-within { border-color:var(--accent) }
  .editor-toolbar { display:flex;flex-wrap:wrap;align-items:center;gap:4px;padding:4px;background:var(--sidebar);border-bottom:1px solid var(--line);border-radius:5px 5px 0 0 }
  .editor-modes,.tool-group { display:flex;flex:none }
  .editor-modes { padding:1px;border:1px solid var(--line);border-radius:5px }
  .format-tools { display:flex;flex:0 1 auto;min-width:0;flex-wrap:wrap;gap:2px 6px }
  .tool-group + .tool-group { padding-inline-start:5px;border-inline-start:1px solid var(--line) }
  button { display:grid;place-items:center;min-height:26px;margin:0;padding:0 5px;border:0;border-radius:4px;background:transparent;white-space:nowrap;line-height:1 }
  button[aria-pressed=true] { background:var(--accent-soft);color:var(--accent) }
  button:focus-visible { outline-offset:-2px }
  .editor-modes button { font-size:11px }
  .format-tools button { width:26px;padding:0 }
  .format-tools button :global(svg) { width:14px;height:14px;margin:0 }
  .visual { position:relative }
  .empty::before { content:var(--editor-placeholder);position:absolute;inset:10px auto auto 10px;color:var(--muted);pointer-events:none }
  .visual :global(.ProseMirror) { min-height:7rem;padding:10px;overflow-wrap:anywhere;outline:none }
  .visual :global(.ProseMirror p) { font-size:inherit;margin:0 0 .45em }
  .visual :global(.ProseMirror p:last-child) { margin-bottom:0 }
  label { display:block;margin:0 }
  textarea { display:block;box-sizing:border-box;width:100%;min-height:7rem;padding:10px;border:0;border-radius:0 0 5px 5px;outline:none;resize:vertical;font-family:monospace }
  textarea:focus-visible { outline:none }
</style>
