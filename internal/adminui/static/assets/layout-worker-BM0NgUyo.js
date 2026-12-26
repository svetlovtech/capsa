/*! @license gifenc 1.0.3 (MIT)
The MIT License (MIT)
Copyright (c) 2017 Matt DesLauriers

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE
OR OTHER DEALINGS IN THE SOFTWARE.

@license react 19.3.1 (MIT)
MIT License

Copyright (c) Meta Platforms, Inc. and affiliates.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

@license react-dom 19.3.1 (MIT)
MIT License

Copyright (c) Meta Platforms, Inc. and affiliates.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

@license scheduler 0.28.0 (MIT)
MIT License

Copyright (c) Meta Platforms, Inc. and affiliates.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

@license three 0.187.0 (MIT)
The MIT License

Copyright © 2010-2026 three.js authors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.

*/
(function(){let e=.02,t=Math.PI*(3-Math.sqrt(5));function n(n,r){let i=new Float32Array(n),a=new Float32Array(n),o=new Float32Array(n),s=6*Math.sqrt(n);for(let e=0;e<n;e++){let r=1-2*(e+.5)/n,c=s*Math.sqrt(1-r*r);i[e]=c*Math.cos(e*t),a[e]=c*Math.sin(e*t),o[e]=s*r}let c=new Uint8Array(n).fill(1),l=[];for(let e=0;e+1<r.length;e+=2){let t=r[e],i=r[e+1];t>=0&&t<n&&i>=0&&i<n&&t!==i&&(c[t]=0,c[i]=0,l.push(t,i))}let u=new Uint16Array(n);for(let e=0;e+1<l.length;e+=2)u[l[e]]++,u[l[e+1]]++;let d=new Uint32Array(n*n+31>>>5),f=new Int32Array(n).fill(-1),p=new Int32Array(l.length);for(let e=0;e+1<l.length;e+=2)p[e]=f[l[e]],f[l[e]]=e,p[e+1]=f[l[e+1]],f[l[e+1]]=e+1;for(let e=0;e<n;e++){let t=e*n;for(let n=f[e];n>=0;n=p[n]){let e=l[n^1];d[t+e>>>5]|=1<<(t+e&31);for(let n=f[e];n>=0;n=p[n]){let e=l[n^1];d[t+e>>>5]|=1<<(t+e&31)}}}let m=[],h=[];for(let e=0;e<n;e++)(c[e]?h:m).push(e);let g=n===0?0:n>1200?300:400;return{n,pairs:Int32Array.from(l),deg:u,x:i,y:a,z:o,dx:new Float32Array(n),dy:new Float32Array(n),dz:new Float32Array(n),islands:c,tick:0,ticks:g,temp:60,decay:(.4/60)**(1/g),cellOf:new Int32Array(n),order:new Uint32Array(n),start:/* @__PURE__ */ new Int32Array(64001),fill:/* @__PURE__ */ new Int32Array(64e3),step(){if(this.tick>=g)return!0;let{dx:t,dy:r,dz:s,cellOf:c,order:l,start:u,fill:f}=this;t.fill(0),r.fill(0),s.fill(0);let p=1/0,_=-1/0,v=1/0,y=-1/0,b=1/0,x=-1/0;for(let e=0;e<n;e++)i[e]<p&&(p=i[e]),i[e]>_&&(_=i[e]),a[e]<v&&(v=a[e]),a[e]>y&&(y=a[e]),o[e]<b&&(b=o[e]),o[e]>x&&(x=o[e]);let S=Math.max(80,Math.max(_-p,y-v,x-b)/39),C=Math.floor((_-p)/S)+1,w=Math.floor((y-v)/S)+1,T=Math.floor((x-b)/S)+1,E=C*w*T;u.fill(0,0,E+1);for(let e=0;e<n;e++){let t=(Math.min(C-1,Math.floor((i[e]-p)/S))*w+Math.min(w-1,Math.floor((a[e]-v)/S)))*T+Math.min(T-1,Math.floor((o[e]-b)/S));c[e]=t,u[t+1]++}for(let e=0;e<E;e++)u[e+1]+=u[e];f.set(u.subarray(0,E));for(let e=0;e<n;e++)l[f[c[e]]++]=e;for(let e=0;e<n;e++){let f=c[e],p=f%T,m=(f/T|0)%w,h=f/(w*T)|0,g=i[e],_=a[e],v=o[e],y=h>0?h-1:0,b=m>0?m-1:0,x=p>0?p-1:0,S=h<C-1?h+1:C-1,E=m<w-1?m+1:w-1,D=p<T-1?p+1:T-1;for(let c=y;c<=S;c++)for(let f=b;f<=E;f++){let p=(c*w+f)*T;for(let c=x;c<=D;c++){let f=p+c;for(let c=u[f];c<u[f+1];c++){let u=l[c];if(u<=e)continue;let f=g-i[u],p=_-a[u],m=v-o[u],h=f*f+p*p+m*m;if(h>=6400)continue;h<.01&&(h=.01);let y=Math.sqrt(h),b=e*n+u,x=1600/y*(d[b>>>5]>>(b&31)&1?.1:1),S=f/y*x,C=p/y*x,w=m/y*x;t[e]+=S,r[e]+=C,s[e]+=w,t[u]-=S,r[u]-=C,s[u]-=w}}}}let{pairs:D,deg:O}=this;for(let e=0;e+1<D.length;e+=2){let n=D[e],c=D[e+1],l=i[c]-i[n],u=a[c]-a[n],d=o[c]-o[n],f=Math.sqrt(l*l+u*u+d*d)||.1,p=(f-40)/f*(6/Math.min(O[n],O[c])),m=l*p,h=u*p,g=d*p;t[n]+=m,r[n]+=h,s[n]+=g,t[c]-=m,r[c]-=h,s[c]-=g}for(let c=0;c<n;c++)t[c]-=i[c]*e,r[c]-=a[c]*e,s[c]-=o[c]*e;if(h.length){let e=0;for(let t=0;t<m.length;t++){let n=m[t];e=Math.max(e,Math.sqrt(i[n]*i[n]+a[n]*a[n]+o[n]*o[n]))}let n=Math.max(3.2*Math.sqrt(h.length),e+12);for(let e=0;e<h.length;e++){let c=h[e],l=Math.sqrt(i[c]*i[c]+a[c]*a[c]+o[c]*o[c])||1e-6,u=(n-l)/l*.6;t[c]+=i[c]*u,r[c]+=a[c]*u,s[c]+=o[c]*u}}let k=this.temp;for(let e=0;e<n;e++){let n=Math.sqrt(t[e]*t[e]+r[e]*r[e]+s[e]*s[e])||1,c=Math.min(n,k);i[e]+=t[e]/n*c,a[e]+=r[e]/n*c,o[e]+=s[e]/n*c}return this.temp*=this.decay,this.tick++,this.tick>=g},positions(e=new Float32Array(n*3)){for(let t=0;t<n;t++)e[t*3]=i[t],e[t*3+1]=a[t],e[t*3+2]=o[t];return e}}}self.onmessage=e=>{let{n:t,pairs:r,every:i=4}=e.data,a=n(t,new Int32Array(r)),o=e=>{let t=a.positions();self.postMessage({positions:t,tick:a.tick,ticks:a.ticks,rest:e},[t.buffer])};if(i)for(;!a.step();)a.tick%i===0&&o(!1);else for(;!a.step(););o(!0)}})();