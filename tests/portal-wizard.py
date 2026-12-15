import sys, json, hmac, hashlib, unittest
from unittest.mock import patch, Mock
sys.path.insert(0,sys.argv.pop(1)+'/server/portal')
import wizard

class Check(unittest.TestCase):
    def test_dns(self):
        with patch.object(wizard,'addresses',return_value={'8.8.8.8'}) as lookup:
            wizard.dns('class.test','8.8.8.8')
            lookup.return_value.add('::1')
            with self.assertRaises(SystemExit): wizard.dns('class.test','8.8.8.8')

    def test_signed(self):
        key=b'a'*64
        with patch.object(wizard.http.client,'HTTPSConnection') as client:
            conn=client.return_value
            res=conn.getresponse.return_value
            def invoke(): wizard.bridge('https://school.test/plugins/class-bridge.php', key)
            for res.status in [404,403,422,503,302]:
                with self.assertRaisesRegex(SystemExit,str(res.status)): invoke()
            res.status=200
            def reply(limit):
                _,_,body,headers=conn.request.call_args.args
                mac=lambda b:hmac.new(key,b,hashlib.sha256).hexdigest()
                self.assertEqual(headers['X-Baci'],mac(body))
                return json.dumps(dict(body='{}',mac=mac((json.loads(body)['nonce']+'{}').encode())))
            res.read.side_effect=reply
            invoke()
            res.read.side_effect=None
            res.read.return_value='{"body":"{}","mac":"bad"}'
            with self.assertRaises(SystemExit): invoke()

unittest.main()
