const form=document.querySelector('form');
function labels(){
 const role=form.elements.role?.value;
 document.getElementById('user-label').textContent=role==='admin'?'نام کاربری مدیر سایت':role?'کد ملی':'نام کاربری';
 document.getElementById('pass-label').textContent=role==='student'?'رمز عبور یا سریال شناسنامه':'رمز عبور سایت';
}
form.addEventListener('change',labels);labels();
