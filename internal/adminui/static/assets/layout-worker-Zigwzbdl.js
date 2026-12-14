/*! @license react 19.3.1 (MIT)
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
(function(){let e=.02,t=Math.PI*(3-Math.sqrt(5));function n(n,r){let i=new Float32Array(n),a=new Float32Array(n),o=new Float32Array(n),s=6*Math.sqrt(n);for(let e=0;e<n;e++){let r=1-2*(e+.5)/n,c=s*Math.sqrt(1-r*r);i[e]=c*Math.cos(e*t),a[e]=c*Math.sin(e*t),o[e]=s*r}let c=new Uint8Array(n).fill(1),l=[];for(let e=0;e+1<r.length;e+=2){let t=r[e],i=r[e+1];t>=0&&t<n&&i>=0&&i<n&&t!==i&&(c[t]=0,c[i]=0,l.push(t,i))}let u=new Uint16Array(n);for(let e=0;e+1<l.length;e+=2)u[l[e]]++,u[l[e+1]]++;let d=[],f=[];for(let e=0;e<n;e++)(c[e]?f:d).push(e);let p=n===0?0:n>1200?300:400;return{n,pairs:Int32Array.from(l),deg:u,x:i,y:a,z:o,dx:new Float32Array(n),dy:new Float32Array(n),dz:new Float32Array(n),islands:c,tick:0,ticks:p,temp:60,decay:(.4/60)**(1/p),cellOf:new Int32Array(n),order:new Uint32Array(n),start:/* @__PURE__ */ new Int32Array(64001),fill:/* @__PURE__ */ new Int32Array(64e3),step(){if(this.tick>=p)return!0;let{dx:t,dy:r,dz:s,cellOf:c,order:l,start:u,fill:m}=this;t.fill(0),r.fill(0),s.fill(0);let h=1/0,g=-1/0,_=1/0,v=-1/0,y=1/0,b=-1/0;for(let e=0;e<n;e++)i[e]<h&&(h=i[e]),i[e]>g&&(g=i[e]),a[e]<_&&(_=a[e]),a[e]>v&&(v=a[e]),o[e]<y&&(y=o[e]),o[e]>b&&(b=o[e]);let x=Math.max(80,Math.max(g-h,v-_,b-y)/39),S=Math.floor((g-h)/x)+1,C=Math.floor((v-_)/x)+1,w=Math.floor((b-y)/x)+1,T=S*C*w;u.fill(0,0,T+1);for(let e=0;e<n;e++){let t=(Math.min(S-1,Math.floor((i[e]-h)/x))*C+Math.min(C-1,Math.floor((a[e]-_)/x)))*w+Math.min(w-1,Math.floor((o[e]-y)/x));c[e]=t,u[t+1]++}for(let e=0;e<T;e++)u[e+1]+=u[e];m.set(u.subarray(0,T));for(let e=0;e<n;e++)l[m[c[e]]++]=e;for(let e=0;e<n;e++){let n=c[e],d=n%w,f=(n/w|0)%C,p=n/(C*w)|0,m=i[e],h=a[e],g=o[e],_=p>0?p-1:0,v=f>0?f-1:0,y=d>0?d-1:0,b=p<S-1?p+1:S-1,x=f<C-1?f+1:C-1,T=d<w-1?d+1:w-1;for(let n=_;n<=b;n++)for(let c=v;c<=x;c++){let d=(n*C+c)*w;for(let n=y;n<=T;n++){let c=d+n;for(let n=u[c];n<u[c+1];n++){let c=l[n];if(c<=e)continue;let u=m-i[c],d=h-a[c],f=g-o[c],p=u*u+d*d+f*f;if(p>=6400)continue;p<.01&&(p=.01);let _=Math.sqrt(p),v=1600/_,y=u/_*v,b=d/_*v,x=f/_*v;t[e]+=y,r[e]+=b,s[e]+=x,t[c]-=y,r[c]-=b,s[c]-=x}}}}let{pairs:E,deg:D}=this;for(let e=0;e+1<E.length;e+=2){let n=E[e],c=E[e+1],l=i[c]-i[n],u=a[c]-a[n],d=o[c]-o[n],f=Math.sqrt(l*l+u*u+d*d)||.1,p=(f-40)/f*(6/Math.min(D[n],D[c])),m=l*p,h=u*p,g=d*p;t[n]+=m,r[n]+=h,s[n]+=g,t[c]-=m,r[c]-=h,s[c]-=g}for(let c=0;c<n;c++)t[c]-=i[c]*e,r[c]-=a[c]*e,s[c]-=o[c]*e;if(f.length){let e=0;for(let t=0;t<d.length;t++){let n=d[t];e+=Math.sqrt(i[n]*i[n]+a[n]*a[n]+o[n]*o[n])}e/=d.length||1;let n=0;for(let t=0;t<d.length;t++){let r=d[t];n+=(Math.sqrt(i[r]*i[r]+a[r]*a[r]+o[r]*o[r])-e)**2}let c=Math.max(3.2*Math.sqrt(f.length),e+2*Math.sqrt(n/(d.length||1))+12);for(let e=0;e<f.length;e++){let n=f[e],l=Math.sqrt(i[n]*i[n]+a[n]*a[n]+o[n]*o[n])||1e-6,u=(c-l)/l*.6;t[n]+=i[n]*u,r[n]+=a[n]*u,s[n]+=o[n]*u}}let O=this.temp;for(let e=0;e<n;e++){let n=Math.sqrt(t[e]*t[e]+r[e]*r[e]+s[e]*s[e])||1,c=Math.min(n,O);i[e]+=t[e]/n*c,a[e]+=r[e]/n*c,o[e]+=s[e]/n*c}return this.temp*=this.decay,this.tick++,this.tick>=p},positions(e=new Float32Array(n*3)){for(let t=0;t<n;t++)e[t*3]=i[t],e[t*3+1]=a[t],e[t*3+2]=o[t];return e}}}self.onmessage=e=>{let{n:t,pairs:r,every:i=4}=e.data,a=n(t,new Int32Array(r)),o=e=>{let t=a.positions();self.postMessage({positions:t,tick:a.tick,ticks:a.ticks,rest:e},[t.buffer])};if(i)for(;!a.step();)a.tick%i===0&&o(!1);else for(;!a.step(););o(!0)}})();