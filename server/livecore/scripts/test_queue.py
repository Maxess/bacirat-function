import unittest
import tempfile
from pathlib import Path
from unittest.mock import patch
import movie_queue as queue
import delivery


class Queue(unittest.TestCase):
    def test_pressure_defers_render_only(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(queue,'WORK',Path(tmp)), patch.object(queue,'invoke',return_value={'result':'accepted'}) as send:
            root=Path(tmp)
            with patch('os.getloadavg',return_value=(0,0,0)):
                for kb,pressure in [(510000,True),(800000,False)]:
                    (root/'meminfo').write_text(f'MemAvailable: {kb} kB')
                    self.assertEqual(queue.resource_pressure(root),pressure)
            with patch.object(queue,'resource_pressure',return_value=True):
                self.assertEqual(queue.media('a'*24),dict(result='failed',reason='pressure'))
                send.assert_not_called()
                self.assertEqual(queue.media('a'*24,{'permit':True})['result'],'accepted')

    def test_movie_part_budget(self):
        from transport import movie_limit
        self.assertEqual(movie_limit('bale'),47_500_000)
        self.assertEqual(movie_limit('rubika'),42_750_000)
        self.assertEqual(movie_limit('telegram'),delivery.PART_LIMIT)

    def test_capture_failure_never_requests_permit(self):
        epoch='c'*24
        events=[]
        def control(action, **args):
            if action=='list': return [epoch]
            events.append((action,args))
        with tempfile.TemporaryDirectory() as tmp, patch.object(queue,'WORK',Path(tmp)):
            (Path(tmp)/epoch).mkdir(mode=0o700)
            queue.dispatch(control,queue.process)
        self.assertEqual(events,[('defer',dict(epoch=epoch,reason='capture'))])

    def test_receipt_retry_never_resends(self):
        epoch = 'b'*24
        calls = []
        saved = []
        def control(action, **args):
            if action=='list': return [epoch]
            if action=='permit': return dict(epoch=epoch,until=4000000000)
            saved.append(args)
        def send(permit, path):
            calls.append(path.read_bytes())
            return 'accepted','42'
        with tempfile.TemporaryDirectory() as tmp, patch.object(queue,'WORK',Path(tmp)), patch.object(delivery,'send_video',send), patch.object(delivery,'render',lambda job,path:path.write_bytes(b'film')):
            (Path(tmp)/epoch).mkdir(mode=0o700)
            worker=lambda e,p=None:queue.process(e,p)
            queue.dispatch(control,worker)
            queue.dispatch(control,worker)
            self.assertEqual(calls,[b'film'])
            self.assertEqual(saved,[dict(epoch=epoch,result='accepted',receipt='42')]*2)

    def test_parts_require_fresh_permits(self):
        epoch='e'*24
        calls=[]
        permits=[]
        def control(action, **args):
            if action=='list':return [epoch]
            if action=='permit':
                permits.append(epoch)
                return dict(epoch=epoch,until=4000000000,caption='Test')
        def send(permit,path):
            calls.append((permit['caption'],path.read_bytes()))
            return 'accepted','ok'
        with tempfile.TemporaryDirectory() as tmp, patch.object(queue,'WORK',Path(tmp)), patch.object(delivery,'send_video',send), patch.object(delivery,'PART_LIMIT',3):
            job=Path(tmp)/epoch
            job.mkdir(mode=0o700)
            (job/'film.mp4').write_bytes(b'abcdef')
            (job/'parts').mkdir()
            (job/'parts/0000.mp4').write_bytes(b'abc')
            (job/'parts/0001.mp4').write_bytes(b'def')
            queue.dispatch(control,queue.process)
            queue.dispatch(control,queue.process)
            self.assertEqual(calls,[('Test · 1/2',b'abc'),('Test · 2/2',b'def')])
            self.assertEqual(permits,[epoch,epoch])

    def test_admin_resend(self):
        epoch='a'*24
        permit=dict(epoch=epoch,until=4000000000,retry_id='b'*24)
        with tempfile.TemporaryDirectory() as tmp, patch.object(queue,'WORK',Path(tmp)), patch.object(delivery,'send_video',return_value=('accepted','42')) as send:
            job=Path(tmp)/epoch
            job.mkdir(mode=0o700)
            (job/'film.mp4').write_bytes(b'film')
            (job/'attempt').touch()
            (job/'result.json').write_text('{"result":"uncertain"}')
            self.assertEqual(queue.process(epoch)['result'],'uncertain')
            self.assertEqual(queue.process(epoch,dict(permit,prepare=True))['result'],'ready')
            for _ in range(2):self.assertEqual(queue.process(epoch,permit)['receipt'],'42')
            send.assert_called_once()
            self.assertTrue((job/'attempt').exists())

    def test_denied(self):
        calls=[]
        def control(action,**kw):return ['a'*24] if action=='list' else []
        def worker(epoch,permit=None):
            calls.append(permit)
            return {'result':'ready'}
        queue.dispatch(control,worker)
        self.assertEqual(calls,[None])


if __name__=='__main__': unittest.main()
