import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from render import render


@unittest.skipUnless(shutil.which(os.getenv('FFMPEG','ffmpeg')), 'ffmpeg required')
class Timeline(unittest.TestCase):
    def test_overlapping_tracks_and_return_to_single_board(self):
        cmd=[os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror']
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            for i,(source,at,end,color) in enumerate([(64,0,5000,'white'),(2,1000,4000,'red'),
                    (4,2000,3000,'blue'),(2,2000,3000,'green'),(1,1000,2000,''),(16,2000,3000,''),(1,2000,4000,'')]):
                path=root/f'track-{1700000000000+end}-{1700000000000+at}-{source}-{i}'
                if color:
                    args=[f'color={color}:s=160x100:r=5:d={(end-at)/1000}','-c:v','libvpx',str(path)+'.ivf']
                else:
                    args=[f'sine=frequency={300+i*100}:duration={(end-at)/1000}','-c:a','libopus',str(path)+'.ogg']
                subprocess.run(cmd+['-f','lavfi','-i']+args,check=True)
            film=root/'film.mp4'
            render(root,film)
            raw=subprocess.check_output(cmd+['-i',str(film),'-an','-vf','fps=10,scale=80:45','-pix_fmt','rgb24','-f','rawvideo','-'])
            self.assertLessEqual(abs(len(raw)//10800-50),1)
            def colors(n):
                frame=raw[10800*n:10800*(n+1)]
                return [sum(p[k]>90 and p[k]>max(p[(k+1)%3],p[(k+2)%3])+60 for p in zip(frame[::3],frame[1::3],frame[2::3]))>30 for k in range(3)]
            self.assertEqual(colors(5),[False]*3)
            self.assertEqual(colors(15),[True,False,False])
            self.assertEqual(colors(25),[True]*3)
            self.assertEqual(colors(35),[True,False,False])
            self.assertEqual(colors(45),[False]*3)
            pcm=subprocess.check_output(cmd+['-i',str(film),'-vn','-ar','8000','-ac','1','-f','s16le','-'])
            self.assertEqual([any(pcm[n*16000+4000:n*16000+12000]) for n in range(5)],[False,True,True,True,False])

    def test_resolution_switch_does_not_reset_overlays(self):
        import struct
        cmd=[os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror']
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            path=root/'track-1700000004000-1700000000000-4-1.ivf'
            with path.open('wb') as out:
                for i,(color,size) in enumerate([('black','320x180'),('white','640x360'),
                                                 ('black','160x90'),('white','320x180')]):
                    part=root/f'{i}.ivf'
                    subprocess.run(cmd+['-f','lavfi','-i',f'color={color}:s={size}:r=5:d=1',
                                        '-c:v','libvpx',str(part)],check=True)
                    with part.open('rb') as src:
                        header=src.read(32)
                        if not i:out.write(header[:24]+struct.pack('<I',20)+header[28:])
                        for j in range(5):
                            n,_=struct.unpack('<IQ',src.read(12))
                            out.write(struct.pack('<IQ',n,i*5+j)+src.read(n))
            film=root/'film.mp4'
            render(root,film)
            data=subprocess.check_output(cmd+['-i',str(film),'-an','-vf','fps=1,crop=4:4:800:450,scale=1:1',
                                              '-pix_fmt','gray','-f','rawvideo','-'])
            self.assertEqual([v>128 for v in data],[False,True,False,True])
