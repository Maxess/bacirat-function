import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from render import render


class AudioClock(unittest.TestCase):
    @unittest.skipUnless(shutil.which(os.getenv('FFMPEG','ffmpeg')), 'ffmpeg required')
    def test_late_screen_audio(self):
        cmd=[os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror']
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            subprocess.run(cmd+['-f','lavfi','-i','color=s=160x100:r=2:d=4','-c:v','libvpx',str(root/'1700000000000-64-1.ivf')],check=True)
            subprocess.run(cmd+['-f','lavfi','-i','sine=frequency=440:duration=1','-c:a','libopus',str(root/'1700000001500-16-2.ogg')],check=True)
            film=root/'film.mp4'
            render(root,film)
            pcm=subprocess.check_output(cmd+['-i',str(film),'-map','0:a','-ar','8000','-ac','1','-f','s16le','-'])
            self.assertGreater(len(pcm),48000)
            self.assertFalse(any(pcm[:16000]))
            self.assertTrue(any(pcm[26000:37000]))

    def test_two_opus_tracks_and_three_views(self):
        cmd=[os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror']
        if not shutil.which(cmd[0]): self.skipTest('ffmpeg required')
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            for source,delay in [(4,96),(2,144),(64,857)]:
                subprocess.run(cmd+['-f','lavfi','-i','color=s=160x100:r=3:d=2','-c:v','libvpx',str(root/f'{1700000000000+delay}-{source}-1.ivf')],check=True)
            for source,delay in [(1,0),(16,95)]:
                subprocess.run(cmd+['-f','lavfi','-i','sine=frequency=440:duration=3','-ac','2','-c:a','libopus',str(root/f'{1700000000000+delay}-{source}-2.ogg')],check=True)
            film=root/'film.mp4'
            render(root,film)
            pcm=subprocess.check_output(cmd+['-i',str(film),'-map','0:a','-ar','8000','-ac','1','-f','s16le','-'])
            self.assertGreater(len(pcm),47000)
            self.assertTrue(any(pcm[44000:47000]))

    def test_empty_share_and_backwards_board(self):
        import struct
        from render import prepare_video
        ff=os.getenv('FFMPEG','ffmpeg')
        if not shutil.which(ff): self.skipTest('ffmpeg required')
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            board=root/'1700000000000-64-1.ivf'
            share=root/'1700000000001-4-2.ivf'
            subprocess.run([ff,'-v','error','-f','lavfi','-i','color=s=160x100:r=5:d=2','-c:v','libvpx',str(board)],check=True)
            raw=bytearray(board.read_bytes())
            share.write_bytes(raw[:32])
            offset=32
            for pts in (0,18000,9000,54000,72000,90000,108000,126000,144000,162000):
                struct.pack_into('<Q',raw,offset+4,pts)
                offset+=12+struct.unpack_from('<I',raw,offset)[0]
            struct.pack_into('<II',raw,16,90000,1)
            board.write_bytes(raw)
            scratch=root/'scratch'
            scratch.mkdir()
            fixed,_=prepare_video(board,scratch)
            self.assertNotEqual(fixed,board)
            self.assertEqual(prepare_video(share,scratch),(None,0))
            render(root,root/'film.mp4')
            self.assertEqual(board.read_bytes(),raw)
            self.assertEqual(share.stat().st_size,32)
            board.unlink()
            with self.assertRaises(ValueError): render(root,root/'empty.mp4')

    @unittest.skipUnless(shutil.which(os.getenv('FFMPEG','ffmpeg')), 'ffmpeg required')
    def test_composite_survives_gap_and_resumes(self):
        cmd=[os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror']
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            for delay,color in [(0,'white'),(2000,'red')]:
                subprocess.run(cmd+['-f','lavfi','-i',f'color={color}:s=160x100:r=5:d=0.6','-c:v','libvpx',str(root/f'{1700000000000+delay}-128-1.ivf')],check=True)
            subprocess.run(cmd+['-f','lavfi','-i','sine=duration=4','-c:a','libopus',str(root/'1700000000000-1-2.ogg')],check=True)
            film=root/'film.mp4'
            render(root,film)
            for second,expected in [('1.5',(255,255,255)),('3.5',(255,0,0))]:
                raw=subprocess.check_output(cmd+['-i',str(film),'-ss',second,'-vf','crop=2:2:800:450','-frames:v','1','-pix_fmt','rgb24','-f','rawvideo','-'])
                self.assertEqual(len(raw),12)
                for actual,want in zip(raw,expected): self.assertLess(abs(actual-want),15)

    @unittest.skipUnless(shutil.which(os.getenv('FFMPEG','ffmpeg')), 'ffmpeg required')
    def test_composite_variable_frame_clock_and_audio_tail(self):
        # Sparse board updates, then a moving webcam; no fixed frame rate assumption.
        import struct
        cmd=[os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror']
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            scene=root/'1700000000000-128-1.ivf'
            subprocess.run(cmd+['-f','lavfi','-i','color=white:s=160x100:r=5:d=0.6',
                '-f','lavfi','-i','color=red:s=160x100:r=5:d=0.6',
                '-filter_complex','[0:v][1:v]concat=n=2:v=1:a=0','-r','5','-c:v','libvpx',str(scene)],check=True)
            data=bytearray(scene.read_bytes())
            struct.pack_into('<II',data,16,90000,1)
            pos=32
            for ms in [0,300,500,3000,3100,3200]:
                struct.pack_into('<Q',data,pos+4,90*ms)
                pos+=12+struct.unpack_from('<I',data,pos)[0]
            self.assertEqual(pos,len(data))
            scene.write_bytes(data)
            subprocess.run(cmd+['-f','lavfi','-i','sine=duration=6','-c:a','libopus',str(root/'1700000000000-1-1.ogg')],check=True)
            film=root/'film.mp4'
            render(root,film)
            raw=subprocess.check_output(cmd+['-i',str(film),'-an','-vf','fps=10,crop=2:2:800:450','-pix_fmt','rgb24','-f','rawvideo','-'])
            self.assertLessEqual(abs(len(raw)//12-60),1)
            self.assertGreater(min(raw[25*12:25*12+3]),230)
            self.assertGreater(raw[32*12],225)
            self.assertLess(raw[32*12+1],25)
            self.assertLess(max(raw[57*12:57*12+3]),80)
