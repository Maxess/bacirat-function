"""Independent loopback book fixture. No production credentials or portal."""
from reportlab.pdfgen.canvas import Canvas
import fitz, http.server, threading, concurrent.futures, urllib.request, time, json
from pathlib import Path

pdf=Canvas('lesson.pdf')
for n in range(120):
    pdf.drawString(40,800,f'Lesson: page {n+1}')
    for j in range(100):
        pdf.line(50,100+j*6,100+(n*j)%400,100+j*6)
    pdf.showPage()
pdf.save()
doc=fitz.open('lesson.pdf')
assert len(doc)==120
for n in range(120):
    doc[n].get_pixmap().save(f'page{n:03}.png')
raw=Path('lesson.pdf').read_bytes()
class Book(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200);self.send_header('Content-Length',str(len(raw)));self.end_headers();self.wfile.write(raw)
    def log_message(self,*args): pass

def load(_):
    with urllib.request.urlopen('http://127.0.0.1:19194/lesson.pdf',timeout=30) as stream:
        return stream.read()==raw

def measure():
    with http.server.ThreadingHTTPServer(('127.0.0.1',19194),Book) as server:
        threading.Thread(target=server.serve_forever,daemon=True).start()
        start=time.monotonic();cpu=time.process_time()
        with concurrent.futures.ThreadPoolExecutor(6) as pool:
            count=sum(pool.map(load,range(300)))
        Path('book.json').write_text(json.dumps(dict(pages=len(doc),bytes=len(raw),downloads=count,seconds=time.monotonic()-start,cpu_seconds=time.process_time()-cpu)))
        server.shutdown()
