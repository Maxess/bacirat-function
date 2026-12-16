<?php
// Render actual lab template with synthetic local account/context helpers.
$staff = $role === 'teacher';
$actor=['identity'=>$staff?$role:'student-1','role'=>$role];
$class=['id'=>1];$cfg=[];$pionLab=['schedule'=>true,'movies'=>true];$choices=[['id'=>11,'label'=>'ریاضی']];$panel=[];
$bellDate='2026-01-01';$schoolName=$classLabel=$pageTitle='کلاس آزمایشی';
function cl_html($s){return htmlspecialchars($s);}
function cl_context(){return ['portal'=>true,'csrf'=>'test'];}
function cl_asset($name){return '/'.$name;}
function cl_href($p){return '/ticket';}
function cl_site_href($p){return '/';}
function cl_pdf_href($p=''){return '/pdf?name='.$p;}
function cl_quality_enabled($cfg){return false;}
function pilotClass($id){return true;}
function cl_persian_digits($s){return $s;}
require 'room-view.php';
