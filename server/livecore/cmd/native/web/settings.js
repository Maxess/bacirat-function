const form=document.querySelector('#sync'),button=form.querySelector('button'),statusBox=document.querySelector('output');
form.onsubmit=async event=>{
 event.preventDefault();button.disabled=true;statusBox.textContent='در حال دریافت اطلاعات از مدرسه…';
 try{
  const result=await fetch(location.pathname,{method:'POST',body:new URLSearchParams(new FormData(form))});
  if(result.ok&&result.redirected){location.reload();return;}
  statusBox.textContent=[409,502].includes(result.status)?await result.text():'ورود مدیر را بررسی کنید.';
 }catch{statusBox.textContent='ارتباط قطع شد. صفحه را تازه کنید.';}
 finally{button.disabled=false;}
};
