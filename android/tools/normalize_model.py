#!/usr/bin/env python3
"""把手办 GLB 归一化到统一高度（默认 1.00m）、脚底 y=0、水平居中，并重算 morph 包围盒。

用法：python3 normalize_model.py <in.glb> <out.glb> [高度米]

背景：个别 GLB 的 morph target accessor 带损坏 min/max（可达 1e37），
Filament 据此计算包围盒会把模型缩成几十像素。统一在文件层归一化后，
App 端无需再依赖包围盒猜测，也避免稀疏 morph 被错误展开。
"""
import json,struct,sys,os,math,array

def read_glb(path):
    d=open(path,'rb').read()
    magic,ver,total=struct.unpack_from('<III',d,0)
    assert magic==0x46546C67, 'not glb'
    off=12; js=None; binc=b''
    while off<len(d):
        clen,ctype=struct.unpack_from('<II',d,off); ch=d[off+8:off+8+clen]
        if ctype==0x4E4F534A: js=json.loads(ch.decode('utf-8'))
        elif ctype==0x004E4942: binc=ch
        off+=8+clen
    return js,binc

def write_glb(path,js,binc):
    jb=json.dumps(js,separators=(',',':'),ensure_ascii=False).encode('utf-8')
    jb+=b' '*((4-len(jb)%4)%4)
    bb=binc+b'\x00'*((4-len(binc)%4)%4)
    total=12+8+len(jb)+8+len(bb)
    with open(path,'wb') as f:
        f.write(struct.pack('<III',0x46546C67,2,total))
        f.write(struct.pack('<II',len(jb),0x4E4F534A)); f.write(jb)
        f.write(struct.pack('<II',len(bb),0x004E4942)); f.write(bb)

def quat_mat(q):
    x,y,z,w=q
    return [[1-2*(y*y+z*z),2*(x*y-z*w),2*(x*z+y*w)],[2*(x*y+z*w),1-2*(x*x+z*z),2*(y*z-x*w)],[2*(x*z-y*w),2*(y*z+x*w),1-2*(x*x+y*y)]]

def node_local(n):
    if 'matrix' in n:
        m=n['matrix']; return [[m[c*4+r] for c in range(4)] for r in range(4)]
    R=quat_mat(n.get('rotation',[0,0,0,1])); S=n.get('scale',[1,1,1]); T=n.get('translation',[0,0,0])
    return [[R[0][0]*S[0],R[0][1]*S[1],R[0][2]*S[2],T[0]],
            [R[1][0]*S[0],R[1][1]*S[1],R[1][2]*S[2],T[1]],
            [R[2][0]*S[0],R[2][1]*S[1],R[2][2]*S[2],T[2]],
            [0,0,0,1]]

def matmul(a,b): return [[sum(a[i][k]*b[k][j] for k in range(4)) for j in range(4)] for i in range(4)]

def world_bbox(js):
    nodes=js['nodes']; parent={}
    for i,n in enumerate(nodes):
        for c in n.get('children',[]): parent[c]=i
    cache={}
    def world(i):
        if i in cache: return cache[i]
        m=node_local(nodes[i]); p=parent.get(i)
        w=m if p is None else matmul(world(p),m)
        cache[i]=w; return w
    lo=[1e9]*3; hi=[-1e9]*3
    for i,n in enumerate(nodes):
        if 'mesh' not in n: continue
        M=world(i)
        for pr in js['meshes'][n['mesh']]['primitives']:
            ai=pr['attributes'].get('POSITION')
            if ai is None: continue
            acc=js['accessors'][ai]; mn=acc.get('min'); mx=acc.get('max')
            if not mn or not mx: continue
            for x in (mn[0],mx[0]):
                for y in (mn[1],mx[1]):
                    for z in (mn[2],mx[2]):
                        p=[M[r][0]*x+M[r][1]*y+M[r][2]*z+M[r][3] for r in range(3)]
                        for k in range(3):
                            lo[k]=min(lo[k],p[k]); hi[k]=max(hi[k],p[k])
    return lo,hi

def acc_values_f32(js,binc,acc):
    typ=acc.get('type'); count=acc.get('count',0)
    comp={'SCALAR':1,'VEC2':2,'VEC3':3,'VEC4':4}[typ]
    vals=[0.0]*(count*comp)
    if 'bufferView' in acc:
        bv=js['bufferViews'][acc['bufferView']]
        base=bv.get('byteOffset',0)+acc.get('byteOffset',0)
        arr=array.array('f'); arr.frombytes(binc[base:base+count*comp*4]); vals=list(arr)
    if 'sparse' in acc:
        sp=acc['sparse']; idx=sp['indices']; val=sp['values']
        ibv=js['bufferViews'][idx['bufferView']]
        ibase=ibv.get('byteOffset',0)+idx.get('byteOffset',0)
        ict=idx['componentType']
        ia=array.array({5121:'B',5123:'H',5125:'I'}[ict])
        ia.frombytes(binc[ibase:ibase+idx['count']*ia.itemsize]); idxs=list(ia)
        vbv=js['bufferViews'][val['bufferView']]
        vbase=vbv.get('byteOffset',0)+val.get('byteOffset',0)
        va=array.array('f'); va.frombytes(binc[vbase:vbase+val['count']*comp*4])
        for k,i in enumerate(idxs):
            for c in range(comp): vals[i*comp+c]=va[k*comp+c]
    return vals,comp

def fix_morph_minmax(js,binc):
    fixed=0
    for m in js.get('meshes',[]):
        for pr in m.get('primitives',[]):
            for t in pr.get('targets',[]) or []:
                ai=t.get('POSITION')
                if ai is None: continue
                acc=js['accessors'][ai]
                try: vals,comp=acc_values_f32(js,binc,acc)
                except Exception: continue
                acc['min']=[min(vals[c::comp]) for c in range(comp)] if vals else [0]*comp
                acc['max']=[max(vals[c::comp]) for c in range(comp)] if vals else [0]*comp
                fixed+=1
    return fixed

def normalize(src,dst,target_height=1.0):
    js,binc=read_glb(src)
    lo,hi=world_bbox(js)
    h=hi[1]-lo[1]
    if not (0.05<h<20): raise SystemExit(f'height out of range: {h}')
    s=target_height/h
    cx=(lo[0]+hi[0])/2.0; cz=(lo[2]+hi[2])/2.0
    parent_of={}
    for i,n in enumerate(js['nodes']):
        for c in n.get('children',[]): parent_of[c]=i
    roots=[i for i in range(len(js['nodes'])) if i not in parent_of]
    js['nodes'].append({'name':'NormalizedRoot','scale':[s,s,s],'translation':[-cx*s,-lo[1]*s,-cz*s],'children':roots})
    scenes=js.get('scenes') or [{}]
    scenes[js.get('scene',0)]['nodes']=[len(js['nodes'])-1]
    js['scenes']=scenes
    fixed=fix_morph_minmax(js,binc)
    write_glb(dst,js,binc)
    js2,b2=read_glb(dst); lo2,hi2=world_bbox(js2)
    return dict(src=os.path.basename(src),orig_h=h,scale=s,new_h=hi2[1]-lo2[1],feet=lo2[1],fixed=fixed)

if __name__=='__main__':
    if len(sys.argv)<3:
        print(__doc__); sys.exit(1)
    h=float(sys.argv[3]) if len(sys.argv)>3 else 1.0
    r=normalize(sys.argv[1],sys.argv[2],h)
    print(f"{r['src']}: {r['orig_h']:.3f}m -> {r['new_h']:.3f}m (scale {r['scale']:.4f}), feetY {r['feet']:.4f}, morph min/max fixed {r['fixed']}")
