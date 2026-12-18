const code=location.hash.slice(1);
history.replaceState(null,'','/guest');
if(/^[a-f0-9]{64}$/.test(code)){
 document.querySelector('[name=code]').value=code;
 document.querySelector('button').disabled=false;
}
