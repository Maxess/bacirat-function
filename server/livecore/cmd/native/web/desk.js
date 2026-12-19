for(const link of document.querySelectorAll('nav a'))if(link.href===location.href)link.setAttribute('aria-current','page');
document.querySelector('#print')?.addEventListener('click',()=>window.print());
const search=document.querySelector('[type=search]');
if(search){
 const norm=s=>s.replaceAll('ي','ی').replaceAll('ك','ک').replace(/[\s\u200c]/g,'').toLowerCase();
 search.oninput=()=>{let n=0;for(const line of document.querySelectorAll('.line')){line.hidden=!norm(line.textContent).includes(norm(search.value));if(!line.hidden)n++}document.querySelector('output').textContent=n.toLocaleString('fa')+' مورد'};
 search.oninput();
}
document.addEventListener('keydown',e=>{if(e.key==='Escape'){const toggle=document.getElementById('rail-switch');if(toggle)toggle.checked=false;}});
