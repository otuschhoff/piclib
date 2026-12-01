<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import {baseKeymap,lift,setBlockType,toggleMark,wrapIn} from 'prosemirror-commands';
  import {history,redo,undo} from 'prosemirror-history';
  import {keymap} from 'prosemirror-keymap';
  import {defaultMarkdownParser,defaultMarkdownSerializer,schema} from 'prosemirror-markdown';
  import {liftListItem,splitListItem,wrapInList} from 'prosemirror-schema-list';
  import {EditorState,type Command} from 'prosemirror-state';
  import {EditorView} from 'prosemirror-view';
  import 'prosemirror-view/style/prosemirror.css';

  let {source,onchange,disabled=false}:{source:string;onchange:(source:string)=>void;disabled?:boolean}=$props();
  let mount:HTMLDivElement,view:EditorView|undefined;
  let showSource=$state(false),stamp=$state(0);
  let loaded='';
  const {strong,em,code}=schema.marks;
  const {paragraph,heading,bullet_list,ordered_list,list_item,blockquote,code_block}=schema.nodes;
  const marks=[
    {label:'Bold',mark:strong,text:'B'},{label:'Italic',mark:em,text:'I'},{label:'Inline code',mark:code,text:'Code'},
  ];
  const blocks=[
    {label:'Paragraph',run:setBlockType(paragraph)},{label:'Heading',run:setBlockType(heading,{level:3})},
    {label:'Bulleted list',run:wrapInList(bullet_list)},{label:'Numbered list',run:wrapInList(ordered_list)},
    {label:'Quote',run:wrapIn(blockquote)},{label:'Code block',run:setBlockType(code_block)},
    {label:'Outdent',run: (state,dispatch)=>liftListItem(list_item)(state,dispatch)||lift(state,dispatch)},
  ] satisfies {label:string;run:Command}[];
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
      attributes:{role:'textbox','aria-label':'Comment visual editor','aria-multiline':'true'},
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

<div class="comment-editor">
  <div class="editor-modes" role="group" aria-label="Comment editing mode">
    <button type="button" aria-pressed={!showSource} onclick={()=>showSource=false}>Visual</button>
    <button data-comment-source type="button" aria-pressed={showSource} onclick={()=>showSource=true}>Markdown source</button>
  </div>
  <div hidden={showSource}>
    <div class="format-tools" role="group" aria-label="Comment formatting">
      {#each marks as {label,mark,text}}
        <button type="button" {disabled} aria-label={label} title={label} aria-pressed={pressed(mark)} onclick={()=>run(toggleMark(mark))}>{text}</button>
      {/each}
      {#each blocks as block}
        <button type="button" {disabled} onclick={()=>run(block.run)}>{block.label}</button>
      {/each}
    </div>
    <div class="visual" bind:this={mount}></div>
  </div>
  {#if showSource}
    <label><span class="sr-only">Comment source</span>
      <textarea value={source} oninput={event=>onchange(event.currentTarget.value)}
        {disabled} rows="6" spellcheck="false"></textarea>
    </label>
  {/if}
</div>

<style>
  .editor-modes,.format-tools { display:flex;flex-wrap:wrap;gap:4px;margin-block:6px }
  button[aria-pressed=true] { border-color:var(--accent);background:var(--accent-soft);color:var(--accent) }
  button { padding:3px 6px }
  .visual,textarea { box-sizing:border-box;width:100%;border:1px solid var(--line);border-radius:6px }
  .visual :global(.ProseMirror) { min-height:9rem;padding:8px;overflow-wrap:anywhere }
  .visual :global(.ProseMirror p) { font-size:inherit;margin:0 0 .45em }
  .visual :global(.ProseMirror p:last-child) { margin-bottom:0 }
  textarea { font-family:monospace }
</style>
