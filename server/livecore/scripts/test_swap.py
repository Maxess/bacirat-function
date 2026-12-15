import tempfile
import unittest
from pathlib import Path
from portal_swap import prepare, swap


class Swap(unittest.TestCase):
    def test_no_overwrite_and_rollback(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            base,old,new=[root/n for n in ('live','old','new')]
            for d in (base,old,new/'overlay'): d.mkdir(parents=True,mode=0o755)
            (old/'app').write_text('original')
            (base/'app').write_text('local edits')
            (new/'overlay/app').write_text('update')
            with self.assertRaises(ValueError): prepare(base,old,new,False)
            (base/'app').write_text('original')
            prepare(base,old,new,False,check=True)
            self.assertFalse((root/"live.pion-swap").exists())
            prepare(base,old,new,False)
            swap(base);self.assertEqual((base/'app').read_text(),'update')
            swap(base);self.assertEqual((base/'app').read_text(),'original')


if __name__=='__main__': unittest.main()
