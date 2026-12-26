# Draws ui/app.ico. Needs Pillow, fonttools and brotli.
import io
from fontTools.ttLib import TTFont
from PIL import Image, ImageChops, ImageDraw, ImageFilter, ImageFont

f=TTFont('ui/saira-semi-condensed-latin-800-normal.woff2'); f.flavor=None
ttf=io.BytesIO(); f.save(ttf); ttf=ttf.getvalue()
N=1024
GOLD=(232,162,58); BONE=(238,234,224)
COL=[(255,220,0),(170,30,255),(0,235,70),(20,110,255),(255,100,0)]

def plate(i,cut):  # square with two opposite corners clipped
    a,b=i,N-i
    return [(a,a),(b-cut,a),(b,a+cut),(b,b),(a+cut,b),(a,b-cut)]

def vgrad(top,bot):
    g=Image.linear_gradient('L').resize((N,N))
    return Image.composite(Image.new('RGB',(N,N),bot),Image.new('RGB',(N,N),top),g).convert('RGBA')

def text(width,slant=0.16):  # slanted CSL as a mask
    font=ImageFont.truetype(io.BytesIO(ttf),600)
    l,t,r,b=font.getbbox('CSL')
    m=Image.new('L',(r-l+200,b-t))
    ImageDraw.Draw(m).text((-l,-t),'CSL',font=font,fill=255)
    m=m.transform(m.size,Image.AFFINE,(1,slant,-slant*m.height/2-60,0,1,0),Image.BICUBIC)
    m=m.crop(m.getbbox())
    return m.resize((width,round(m.height*width/m.width)),Image.LANCZOS)

def icon(small):
    i=6 if small else 36
    out=vgrad((52,64,84),(12,16,23))
    d=ImageDraw.Draw(out)
    if not small:
        # faint diagonal armor stripes
        s=Image.new('RGBA',(N,N)); sd=ImageDraw.Draw(s)
        for x in range(-N,N,96):
            sd.polygon([(x,N),(x+34,N),(x+N+34,0),(x+N,0)],fill=(255,255,255,9))
        out.alpha_composite(s)
        # warm glow from below, as on the CS2 menus
        g=Image.new('RGBA',(N,N)); ImageDraw.Draw(g).ellipse((-200,700,700,1300),fill=(232,140,40,120))
        out.alpha_composite(g.filter(ImageFilter.GaussianBlur(110)))
        d=ImageDraw.Draw(out)
        # crosshair above the lettering
        cx,cy=512,212
        for x0,y0,x1,y1 in [(-92,-9,-34,9),(34,-9,92,9),(-9,-92,9,-34),(-9,34,9,92),(-9,-9,9,9)]:
            d.rectangle((cx+x0,cy+y0,cx+x1,cy+y1),fill=GOLD)
    m=text(900 if small else 760)
    pos=((N-m.width)//2, (770-m.height)//2+20 if small else 345)
    shadow=Image.new('RGBA',(N,N)); shadow.paste((0,0,0,200),(pos[0]+14,pos[1]+18),m)
    out.alpha_composite(shadow if small else shadow.filter(ImageFilter.GaussianBlur(10)))
    fill=vgrad((255,255,255),(255,255,255)) if small else vgrad((255,255,255),(190,184,170))
    layer=Image.new('RGBA',(N,N)); layer.paste(fill.crop((0,0)+m.size),pos,m); out.alpha_composite(layer)
    # LED strip in the five player colors, slanted like the lettering
    y,h=(800,140) if small else (772,62)
    x0,x1=(110,914) if small else (150,874)
    gap=14; w=(x1-x0-4*gap)/5
    st=Image.new('RGBA',(N,N)); sd=ImageDraw.Draw(st)
    for k,c in enumerate(COL):
        x=x0+k*(w+gap); sk=h*0.3
        sd.polygon([(x+sk,y),(x+w+sk/2,y),(x+w-sk/2,y+h),(x-sk/2,y+h)],fill=c+(255,))
    if not small: out.alpha_composite(st.filter(ImageFilter.GaussianBlur(28)))
    out.alpha_composite(st)
    cut=170
    mask=Image.new('L',(N,N)); ImageDraw.Draw(mask).polygon(plate(i,cut),fill=255)
    w=40 if small else 22   # gold border, the same width on every edge
    ring=mask.copy(); ImageDraw.Draw(ring).polygon(plate(i+w,cut-round(w*0.6)),fill=0)
    out.paste(Image.new('RGBA',(N,N),GOLD+(255,)),(0,0),ring)
    out.putalpha(mask)
    return out

big,sm=icon(False),icon(True)
sizes=[16,20,24,32,40,48,64,128,256]
ims=[(sm if n<=40 else big).resize((n,n),Image.LANCZOS) for n in sizes]
ims[-1].save('ui/app.ico',sizes=[(n,n) for n in sizes],append_images=ims[:-1])
big.save('dist/CS2Lights-icon.png')
sheet=Image.new('RGB',(900,480),(32,32,36))
p=big.resize((420,420),Image.LANCZOS); sheet.paste(p,(20,30),p)
x=480
for n in (128,64,48,32,24,16):
    im=Image.open('ui/app.ico').ico.getimage((n,n)).convert('RGBA')
    sheet.paste(im,(x,240-n//2),im); x+=n+18
sheet.save('/tmp/icon/preview.png')
