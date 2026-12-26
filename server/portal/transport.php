<?php
declare(strict_types=1);
function bridgeMac(string $key,string $body): string
{
    if (strlen($key)<32) throw new InvalidArgumentException();
    return hash_hmac('sha256',$body,$key);
}
function exchangeSchool(array $config,string $action,array $payload=[]): array
{
    $nonce = bin2hex(random_bytes(24));
    $body = json_encode(['action'=>$action,'nonce'=>$nonce,'at'=>time(),'data'=>$payload],JSON_THROW_ON_ERROR);
    $key = $config['key'];
    $ch = curl_init($config['url']);
    curl_setopt_array($ch,[CURLOPT_PROTOCOLS=>CURLPROTO_HTTPS,CURLOPT_RETURNTRANSFER=>true,CURLOPT_TIMEOUT=>45,
        CURLOPT_POSTFIELDS=>$body,CURLOPT_HTTPHEADER=>['Content-Type: application/json','X-Baci: '.bridgeMac($key,$body)]]);
    $reply = curl_exec($ch);
    if (!$reply || curl_getinfo($ch,CURLINFO_RESPONSE_CODE)!==200) throw new RuntimeException('School unavailable');
    $result = json_decode($reply,true,32,JSON_THROW_ON_ERROR);
    if (!hash_equals(bridgeMac($key,$nonce.$result['body']),$result['mac'])) throw new RuntimeException('Invalid response');
    return json_decode($result['body'],true,32,JSON_THROW_ON_ERROR);
}
