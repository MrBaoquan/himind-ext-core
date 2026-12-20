// Explicit artwork allowlist. Unknown projects and author-supplied assets are never rewritten.
// Run with node render.mjs <path-to-frontend> [--write] from this directory.
import {createRequire} from 'node:module';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import fs from 'node:fs/promises';
import {createHash} from 'node:crypto';
import assert from 'node:assert/strict';
const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '../..');
const read = async file => JSON.parse(await fs.readFile(file, 'utf8'));
const {chromium} = createRequire(path.resolve(process.argv[2] || '.', 'package.json'))('playwright');
const marks = await read(path.join(here, 'marks.json'));
const catalog = (await read(path.join(root,'extensions.json'))).extensions;
const palettes = {
  indigo:['#3548ba','#7789fa','#dbe5ff'], ocean:['#1366ab','#26acd6','#d3edff'],
  teal:['#007665','#19b598','#cbf5ea'], violet:['#6844b7','#b087f5','#eadfff'],
  amber:['#a25013','#ec9c25','#ffebc7'], rose:['#b33159','#f47d80','#ffdce4'],
  midnight:['#161c39','#7187bc','#101735']
};
function svg([tone, ,drawing], expert) {
  const [ink,accent,tint]=palettes[tone];
  const deep = expert || tone === 'midnight';
  const fg=deep?'#ffffff':ink;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256" viewBox="0 0 48 48" style="color:${fg};--accent:${deep?tint:accent}">
  <defs><linearGradient id="bg" x2=".4" y2="1"><stop stop-color="${deep?ink:'#ffffff'}"/><stop offset="1" stop-color="${deep?ink:tint}"/></linearGradient>
    <linearGradient id="light" x2=".35" y2="1"><stop stop-color="white" stop-opacity=".2"/><stop offset="1" stop-color="${ink}" stop-opacity=".05"/></linearGradient>
  </defs>
  <style>.ink,.cut{fill:none;stroke-width:3.2}.ink{stroke:currentColor}.cut{stroke:${deep?ink:'white'}}.accent{fill:var(--accent)}.pop{fill:${deep?accent:tint}}.fine{stroke-width:2.3}</style>
  <rect width="48" height="48" rx="12" fill="url(#bg)"/>
  <rect width="47" height="47" x=".5" y=".5" rx="11.5" fill="url(#light)" stroke="${fg}" stroke-opacity=".12"/>
  <g transform="translate(8 8)" fill="currentColor" stroke-linecap="round" stroke-linejoin="round">${drawing}</g></svg>`;
}
const browser=await chromium.launch(process.env.CHROMIUM_EXECUTABLE
  ? {executablePath:process.env.CHROMIUM_EXECUTABLE}
  : process.platform==='win32'?{channel:'msedge'}:{});
try {
  const page=await browser.newPage({viewport:{width:256,height:256}});
  const rows=[], hashes=new Map();
  assert(Object.keys(marks).every(k=>catalog.some(item=>item.path===k)));
  for(const item of catalog){
    const dir=path.resolve(root,item.path);
    assert(dir.startsWith(root+path.sep));
    const manifest=await read(path.join(dir,item.type+'.json'));
    const mark=Object.hasOwn(marks,item.path)?marks[item.path]:null;
    if(mark && process.argv.includes('--write')){
      assert.equal(manifest.icon,'assets/icon.png');
      await page.setContent('<style>body{margin:0}svg{display:block}</style>'+svg(mark,item.type==='expert'));
      await fs.mkdir(path.join(dir,'assets'),{recursive:true});
      await page.screenshot({path:path.join(dir,manifest.icon),omitBackground:true});
    }
    const icon = manifest.icon && path.resolve(dir,manifest.icon);
    assert(icon?.startsWith(dir+path.sep),item.path);
    const png=await fs.readFile(icon);
    const hash=createHash('sha256').update(png).digest('hex');
    const uri='data:image/png;base64,'+png.toString('base64');
    const [width,height]=await page.evaluate(async src=>{
      const img=new Image(); img.src=src; await img.decode();
      return [img.naturalWidth,img.naturalHeight];
    },uri);
    if(mark) assert(width===256 && height===256 && png.length<=262144,item.path);
    if(hashes.has(hash)) console.warn('Review shared identity',hashes.get(hash),item.path);
    hashes.set(hash,item.path);
    rows.push({path:item.path,id:manifest.id,name:manifest.name,version:manifest.version,motif:mark?.[1],hash,width,height,bytes:png.length,uri});
  }
  console.log(`${rows.length} decoded, ${hashes.size} distinct, ${Object.keys(marks).length} designed`);
  if(process.env.ICON_EVIDENCE){
    const out=path.resolve(process.env.ICON_EVIDENCE);
    await fs.mkdir(out,{recursive:true});
    await fs.writeFile(path.join(out,'audit.json'),JSON.stringify(rows.map(({uri,...row})=>row),null,2));
    await page.setViewportSize({width:1260,height:200});
    for(const dark of [false,true]){
      await page.setContent(`<style>body{background:${dark?'#191b23':'#fcfcff'};color:${dark?'#f4f4f7':'#232430'};padding:24px;font:14px "Microsoft YaHei UI"}main{display:grid;grid-template-columns:repeat(4,1fr);gap:5px 18px}article{display:flex;align-items:center;height:67px;gap:12px;border-bottom:1px solid #9496aa29}span{display:block;color:${dark?'#aeafbf':'#636575'};font-size:12px;margin-top:3px}</style><h2>HiMind Agent　扩展身份　48 / 32 / 20</h2><main></main>`);
      await page.evaluate(async rows=>{
        for(const row of rows){
          const a=document.createElement('article');
          for(const size of [48,32,20]){const i=new Image(size,size);i.src=row.uri;a.append(i)}
          const b=document.createElement('div');b.textContent=row.name;
          const caption=document.createElement('span');caption.textContent=row.motif||'沿用原标';b.append(caption);
          a.append(b);document.querySelector('main').append(a);
        }
        await Promise.all([...document.images].map(img=>img.decode()));
      },rows.sort((a,b)=>Number(!!b.motif)-Number(!!a.motif)));
      await page.screenshot({path:path.join(out,dark?'extensions-dark.png':'extensions-light.png'),fullPage:true});
    }
  }
} finally {await browser.close()}
