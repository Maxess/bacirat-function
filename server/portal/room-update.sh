#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
[[ $EUID == 0 && -f /etc/baci/full-install ]] || { echo 'فقط برای نصب کامل پرتال با sudo'; exit 1; }
exec 9>/run/baci-install.lock
flock -n 9 || exit 1
src=school-addon/upload/online-classroom
dst=/opt/baci-portal/$src
declare -A previous=(
  [server/portal/bootstrap.php]=0597765a12c63a635468e8dc0ed522d6c199509157ba8a325b73388dd4487565
  [server/portal/cli.php]=bfb772606df4f912dce52e00c4fb4858a8400177d0acfcb837fe5955991f9389
  [$src/book-import.php]=16706a5e5d7edb278eef2f686dc7b74d3ade41aca552bb6ac32d509cc3ebbde1
  [$src/lesson.php]=9c4455b5c6c07207580a22a4dfc5fe5f2a229b5b7a74d42810546345f77dc453
  [$src/api.php]=39fa813f9cf95b28f74ad4c4596e7206d1c74be70435aae437e2e3b01b0f4480
  [$src/index.php]=b1e3000180f2fbddbdfdd520f3aa4cb5550e0288ee9a30f85e6f44d25156a7cc
  [$src/room-view.php]=154b8164cd5537f09816c987d39fcc1f2ace737a38a342edde135e883dc03da8
  [$src/assets/classroom.js]=5e5d9ec42d8f400db8b05f2f5ba44d6a4953e6434cd12fbf0fe92aabb9a7b246
  [server/portal/public/index.php]=bc553f544d35e301d8cd3e2979676c7b7c357210fbef752e431ed98f07ed28a6
)
declare -A prior528=(
  [$src/assets/classroom.js]=9298108b1f56273a86fc68783a8399869c722e891572239008299007ea64f6e8
  [server/portal/public/index.php]=b90d70d2359d5d6dab4a44dee4a9b3aba2f32002eb56143ce23ab26424d9fe72
  [$src/api.php]=289d553eec51bcdfd0f6d2783a0c8544370b90031b0d190cb688528c147e77b0
  [$src/lesson.php]=3a32249048ec43a5ddf4911785a82f38555a90ba956a8621e95fb25fbb37144f
)
declare -A prior527=(
  [$src/assets/classroom.js]=3771db468b3f862be11ee19d6cdf873c0f49cadd1f692a7dec45317189eaf2cd
  [server/portal/public/index.php]=29da9e8531c74a7fb32bf21702a3473bca8efaf65225c54fefae78e908275062
  [$src/recording.php]=bca169aa08e432050e4953a96b4e26840633b65e635e301c393b14723741b263
)
declare -A prior526=(
  [$src/core.php]=a9809172d9850cb23b3f0eede6cdf437919b28940cebf76b831c6ca35ca04fd5
  [$src/assets/classroom.js]=1f98726a58df85cd1aacbba6219f3bef049f1c1fb2597299d4828bafba0168e2
  [server/portal/public/index.php]=b966991ee232497ee502c6523713e783d14cadcd651dda04f09a851a3ce5fc9a
  [$src/api.php]=ea1163b26993f235411f6a6905c3580e157f07cbbadfa917828fdcf6819a688f
)
declare -A prior525=(
  [$src/assets/classroom.js]=34ad6a239f0cb850afd4233c5a1f670502e874e334fd3b23d60f59023b2b8168
  [server/portal/public/index.php]=13c3069bd7abad88dc9ce83d5d3e083fa01d434bc13ca06d32648b2218f3ac69
  [$src/api.php]=9e89963181fbb8df621362fdf6c1aad650d414191f734649c1f205297dadb192
)
declare -A prior524=(
  [$src/activity.php]=25aaaa08f29e4541cecf47b1bbcd97a3ae04f14350a7a4915ef5d8543465a6c6
  [$src/assets/classroom.js]=0f760e55947923503152e262e45243cf081e0420b1ecccef38c889fd5076f676
  [server/portal/public/index.php]=9a6e8c07dbadc493ef6a75ecd5d8de39ad08b553e9f7dbef87c704bd82ee1d04
  [$src/api.php]=c7b4b11d8f1a50e4e68aa6e1818831a19098389f7b5f58f85344c938e80795fd
)
declare -A prior523=(
  [$src/assets/classroom.js]=61203820ab734b57b99ff157e988e01ce979eac4dda91b2f4a13b3c5a7fc6754
  [server/portal/public/index.php]=49f9d0f1b54b91b2b52c6dc6f751167fbea4bd52c16ae4a651c22cc1f0686994
  [$src/api.php]=0af14c39a4b085a01add825accdcf03ddf53abd5a5a9b265e6e2a2edf9c6274c
)
declare -A prior522=(
  [$src/assets/classroom.js]=f6983cf911d37f4807579e9fae71bc7ddbec691677326cea93f2b5450fb3b07d
  [server/portal/public/index.php]=23d1ed1b37200c5898092b817c0a6541aceb7975227381136476984df9b3616b
)
declare -A prior521=(
  [$src/assets/classroom.js]=89ac2956c8c0cb09870f813389d49250d130b4ad4429e394631dc14bd42bee41
  [server/portal/public/index.php]=e913e41b560bb58493649f0d90f26777ca0b24bc39bed5600f76933f3d251610
  [$src/api.php]=6d0d89ce235b73b86a00b57a4833c58772693f3908f151258efd4ea74f608fa7
  [$src/lesson.php]=544cb9dbe2fd0866cce31dfa22177966c1dc91a3ae827d0c11513bb4b7556d93
  [$src/core.php]=a1ad462f6c0646fc57f5201fabd74acc742a4ae4a80322148c3bfbdb45fb28a8
)
declare -A prior520=(
  [$src/assets/classroom.js]=ffe8726c1cc5c425ab146b6957418e88fc567fcd8ca9dfe5b64d36b4947fe264
  [server/portal/public/index.php]=745d680ea4097de85b0c15cd57907eab55857fb171374137b0b342adb945c9fa
  [$src/api.php]=94157ac2cc1709c830b10a1563073e9d5672f7726b8d7c4911b5486108ac3d9c
  [$src/activity.php]=1795f49c10b252308b26a9958a7b749016c23213b583f69f34c3f9d0dfd77cd3
)
declare -A prior519=(
  [$src/assets/classroom.js]=6d45d0a77f02721a8e47a08b38d915b5b4149e524b9be55fc2119e5a3ac52acf
  [server/portal/public/index.php]=b097ee4081d517d6e00b06272f1deac653e49fff6e2b97bc986fdb1462315935
)
declare -A prior518=(
  [$src/recording.php]=bec74aa2946eaf8170cefb8245043f36df2d290bcc4e4b351df6997dbe4f66af
  [$src/assets/classroom.js]=e657f0802cdc5302b89beaaa540bbf88bb786ddcf536a3249b1faba74dfff295
  [$src/recordings-view.php]=9b21a5bc96e8cd50366c9070a392e33c9d627b27bf22179e02204208421e04a0
  [server/portal/dashboard.php]=ad881767c73d92c1d3239dadea5fdf6681064a0b206924c84263de7a12f889fb
  [server/portal/public/index.php]=f5a257e419119534591197a81a4d7d21239cdce19da8d629fc14729c8df78940
)
declare -A prior517=(
  [$src/media.php]=291cc5214259c1507a6e3ef8c2c252a764dfc82225895cad17ec85d47ef558c5
  [$src/assets/classroom.js]=6d414ee9ccf79b699ab474ac42e14044374ffa559aa047d97cf62137b5ddbdc9
  [$src/recordings-view.php]=ddeb386020e93e44a12315422a1011fe06976e6c8ef94af462c3e7f16344c131
  [server/portal/bootstrap.php]=185a9442655ea2d60d8bc98a83b69e6f5a34a2617b992654836567a0a7805c51
  [server/portal/public/index.php]=f69d906adb85e0ecd1b0b6f557c208a5e35f94c7f9a6c5748066a2b22e846862
  [server/portal/data.php]=61c57c6d131abe8812145be2f5fe9aa3b59d61a3fe9eb6f2c29bf670c9c1db2c
)
declare -A prior516=(
  [$src/lesson.php]=842b66ba46c51747ffb9b1aedbb0cb409a3b68cc58d59f43c0085127ef50d6bd
  [$src/store.php]=141705138bff73043f7d0c8c9ab4b33ad7bb6d11fbb80ac3837608fc25719d93
  [$src/api.php]=bb6293ecb601f0c71a4e0389e9ec6ae25be60d53c2b9058724945a14c9c48675
  [server/portal/dashboard.php]=f6bda5fef8bd8872cb9ffe2da6d2e1f464325284bfca5b8e501b95c69dc5b2f8
  [server/portal/bootstrap.php]=88099d0984819ae9d00d5de14aa4003d53a2a7a50ba17f587dfbbce596040da7
  [server/portal/public/index.php]=f86178d562f78acaf050f7ff7fbcd7c8b1b0fe89b8fb4ea0fc0ff43f12a542c0
)
declare -A prior515=(
  [$src/lesson.php]=f44406594e34b0d05a226b62efb8deb73f01d57e6622eb2cce0934f14e30f54b
  [$src/assets/classroom.js]=406bb39e927f738602f5dd3d3a9483f4982316c5dcdeecfcbcdf7131cdf59423
  [server/portal/dashboard.php]=50813563d5bc6c68d45930bc2c1abef0c0f71464b59183d8c41fbaa49ecf9ccf
  [server/portal/bootstrap.php]=81c547c8d4b618ceb238cc546149d0db27617fbaf622be36b4039a4313c6245f
  [server/portal/public/index.php]=d41be1ae8a2c263f12ddf56e85d08e5d39ae71f996f8f49d275728908c0d10de
)
declare -A prior514=(
  [$src/lesson.php]=50f82d7e1a8d452e27c2d563727d15125066b7753e9c1ecaf769f590915c7397
  [$src/school.php]=1a34668f3da4eae3e844fe4fa47664192cd70d14d0b2ca531808e01b480357d3
  [$src/assets/classroom.js]=72a83bca04e0851356adff551e6dd06673d6b415b55b583b29fde0f8bba4b0ff
  [server/portal/dashboard.php]=2b38c6712b8e203576f60c054100818c98b6d17322171e39f094a72d05ba4271
  [server/portal/bootstrap.php]=6ab4652906ece0575a99b6cea65808af1a454c22b57db7147c53272fd9168981
  [server/portal/public/index.php]=d58c43a342b8d38388f4a91796c593f3427d5812bb5a7c1d1c67291b2a6af142
)
declare -A latest=(
  [$src/school.php]=8c82f7ae72620ef1616963d2e5286a016975e22567890bc0f891aa4ac0eaaffa
  [$src/recording.php]=033e5512d44ee54b435a92fa97a82f8ff15b42049e7caf437a69bd3c1575edf9
  [$src/recordings-view.php]=10c41b76123d6d54ce435c5c6bc802c23008170d244510fc72819c60d50e8009
  [server/portal/dashboard.php]=091742dade48238ad9b6ea9530291a37e7de65a0ff9c7462c872eab1fdddf448
  [server/portal/public/portal.css]=919fac837c363124cec36517345890492e47552739feb56be243d4fbe683c33b
  [server/portal/bootstrap.php]=dee18e55b9d17302dc6341bf047f4d4b5ab8073700065809e3dea67703161a2f
  [server/portal/public/index.php]=aafd4a35b8959a28e2b1aee908bdfb07a58311ddd3ca61642d8b9dac8698d401
)
declare -A pins=(
  [$src/activity.php]=${prior520[$src/activity.php]}
  [$src/media.php]=${prior517[$src/media.php]}
  [server/portal/data.php]=${prior517[server/portal/data.php]}
  [$src/store.php]=${prior516[$src/store.php]}
  [$src/school.php]=${latest[$src/school.php]}
  [$src/recording.php]=${latest[$src/recording.php]}
  [$src/recordings-view.php]=${latest[$src/recordings-view.php]}
  [server/portal/cli.php]=${previous[server/portal/cli.php]}
  [$src/book-import.php]=${previous[$src/book-import.php]}
  [$src/api.php]=${previous[$src/api.php]}
  [$src/index.php]=${previous[$src/index.php]}
  [$src/lesson.php]=028f37a1cd57413d0c570a022612d1bb52540ed2ead60e606b48f299f8ab214d
  [server/portal/bootstrap.php]=41809450c1b816e52c4875f3398752214af7ba7c96a91888ad4e9ac49fb26b5a
  [$src/core.php]=67e80d4393f92752c4ad10039df08bec901a578fce1b0f4906429d9e66ae96df
  [$src/assets/classroom.js]=56a3b22a5b5154f70cbacdd3c90866f97e38beb24dba0f381bce92cbcbc65850
  [$src/assets/classroom-entry.js]=4a8419aa3439e6e686c0f0d0ce32ad339ff150a69c80c152397075bedd6e3cdd
  [$src/room-view.php]=01a9f28270c4e5c31b66f05a6e877e9fa48faa7d9ec6271355f49ec14c2c00ca
  [server/portal/dashboard.php]=b232c4d4c23cae39db1715a96b13e11f5f31a176ced176c90ac3ac9203cee7f4
  [server/portal/public/index.php]=cd82fc057eaecd67511536641c15901da0c63267cb055739d8f1c76617c6d6f4
  [server/portal/public/portal.css]=3455ce4edb2c9bbdf70b53bfa5890f0649e11a9b77cba9505ad7b4e48e1ddb18
)
for file in "${!pins[@]}"; do
  target=/opt/baci-portal/$file
  cmp -s "$file" "$target" && continue
  hash=$(sha256sum "$target" | cut -d' ' -f1)
  if [[ $hash == "${prior528[$file]:-}" || $hash == "${prior527[$file]:-}" || $hash == "${prior526[$file]:-}" || $hash == "${prior525[$file]:-}" || $hash == "${prior524[$file]:-}" || $hash == "${prior523[$file]:-}" || $hash == "${prior522[$file]:-}" || $hash == "${prior521[$file]:-}" || $hash == "${prior520[$file]:-}" || $hash == "${prior519[$file]:-}" || $hash == "${prior518[$file]:-}" || $hash == "${prior517[$file]:-}" || $hash == "${prior516[$file]:-}" || $hash == "${prior515[$file]:-}" || $hash == "${prior514[$file]:-}" || $hash == "${previous[$file]:-}" || $hash == "${latest[$file]:-}" ]]; then
    if [[ $file == *.php ]]; then php -l "$file"; fi
    continue
  fi
  if [[ $file == "$src/assets/classroom.js" && $hash == d7d5ffe9d646888e2e56504186e19a3b79a995dab7e97edf2872fb82000dc8c4 ]]; then continue; fi
  if [[ $file == server/portal/public/index.php && $hash == 75f3044efc927334a506b659518146d0ffd94e541071d4f23457fc66792bf886 ]]; then php -l "$file"; continue; fi
  if [[ $hash != "${pins[$file]}" && ! ( $file == "$src/assets/classroom.js" && $hash == 3870ba7665bcec5584c8d37becb5ee6a635035c8c8777911d6b4e4ced5654d24 ) ]]; then
    echo "فایل محلی متفاوت است: $file"; exit 1
  fi
  if [[ $file == *.php ]]; then php -l "$file"; fi
done
php -l server/portal/groups.php
install -m 0644 server/portal/groups.php /opt/baci-portal/server/portal/groups.php
install -d -m 0755 /opt/baci-portal/server/portal/fonts
install -m 0644 server/portal/fonts/* /opt/baci-portal/server/portal/fonts/
for file in "${!pins[@]}"; do
  target=/opt/baci-portal/$file
  cmp -s "$file" "$target" && continue
  install -m 0600 "$target" "/etc/baci/${file//\//_}.before-529"
  tmp=$(mktemp "$target.XXXXXX")
  install -m 0644 "$file" "$tmp"
  mv "$tmp" "$target"
done
bash server/portal/prepare-assets.sh /opt/baci-portal
systemctl start school-classroom-sfu.service school-classroom-admission.service school-classroom-https.service php8.3-fpm
install -m 0644 server/portal/measure.py /opt/baci-portal/server/portal/measure.py
bash server/portal/economy.sh
systemctl reload php8.3-fpm
if [[ -f /opt/school-classroom-recorder/releases/0.4.23/recording.py ]]; then
  runuser -u www-data -- php -r '
  require "/opt/baci-portal/server/portal/bootstrap.php";
  if ($s->rows("active",1)) { fwrite(STDERR,"برای به‌روزرسانی ضبط، پس از پایان کلاس‌ها دوباره اجرا کنید.\n"); exit(1); }
  foreach (cl_rec_pending($s) as $job) if (($job["flight"]["until"] ?? 0)>time()) { fwrite(STDERR,"ارسال فیلم در جریان است؛ بعداً دوباره اجرا کنید.\n"); exit(1); }'
  python3 -IB server/portal/recorder-retry.py
fi
runuser -u www-data -- php -r '
require "/opt/baci-portal/server/portal/bootstrap.php";
$_SERVER["HTTPS"]="on";
$_SERVER["HTTP_HOST"]=parse_url($config["site_origin"],PHP_URL_HOST);
try { cl_rpc(cl_config(),"","ListRooms",["names"=>[]]); }
catch (Throwable $e) { fwrite(STDERR,"ROOM-RPC: ارتباط داخلی با رسانه تأیید نشد.\n"); exit(1); }
echo "ROOM-RPC: OK\n";'
domain=$(awk 'NR==1{print $1}' /etc/baci/portal.caddy)
for js in classroom-entry board room-attention classroom livekit-client.umd; do
  expected="$dst/assets/$js.js"
  if [[ $js == livekit-client.umd ]]; then expected=/var/lib/baci-portal/livekit-client.umd.js; fi
  curl -fsS --max-time 10 --resolve "$domain:443:127.0.0.1" "https://$domain/?app=room&route=asset&name=assets/$js.js" | cmp -s - "$expected" || { echo "ROOM-ASSET: $js"; exit 1; }
done
echo 'ROOM-ASSETS: OK'
runuser -u www-data -- php <<'PHP'
<?php
require '/opt/baci-portal/server/portal/bootstrap.php';
$body='{"event":"portal_probe"}';
$head=cl_b64url('{"alg":"HS256","typ":"JWT"}');
$claims=cl_b64url(json_encode(['iss'=>$config['api_key'],'exp'=>time()+45,'sha256'=>base64_encode(hash('sha256',$body,true))]));
$jwt="$head.$claims.".cl_b64url(hash_hmac('sha256',"$head.$claims",$config['api_secret'],true));
$ch=curl_init($config['site_origin'].'/plugins/school-plugins.php?plugin=school-classroom&route=events');
curl_setopt_array($ch,[CURLOPT_RETURNTRANSFER=>true,CURLOPT_TIMEOUT=>10,CURLOPT_PROXY=>'',CURLOPT_POSTFIELDS=>$body,
    CURLOPT_HTTPHEADER=>['Content-Type: application/webhook+json','Authorization: '.$jwt]]);
$result=json_decode((string)curl_exec($ch),true);
if (($result['ok']??false)!==true) {
    echo 'ROOM-CALLBACK: HTTP ',curl_getinfo($ch,CURLINFO_RESPONSE_CODE),' CURL ',curl_errno($ch),PHP_EOL; exit(1);
}
echo "ROOM-CALLBACK: OK\n";
PHP
# Counts only: never print raw requests, credentials, or client addresses.
if command -v journalctl >/dev/null; then
  journalctl --since '30 minutes ago' --no-pager -o cat -u school-classroom-https.service -u php8.3-fpm.service 2>/dev/null | awk '
    /route=api/ && /"status":[[:space:]]*502/ {gateway++}
    /baci-portal/ && /max_children/ {pool++}
    /baci-portal.sock/ && /refused|reset by peer|unavailable|timeout/ {socket++}
    END {printf "PORTAL-LOG (30m, journal matches): API-502=%d FPM-LIMIT=%d SOCKET=%d\n",gateway,pool,socket}' || true
fi
