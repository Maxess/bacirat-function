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
