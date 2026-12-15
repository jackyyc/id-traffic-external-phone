package arhud

import (
 "encoding/binary"
 "net"
 "os"
 "path/filepath"
 "testing"
)

func TestLinuxPacketExchange(t *testing.T) {
 for _,oversized:=range []bool{false,true} {
  path:=filepath.Join(t.TempDir(),"control.sock")
  listener,e:=net.ListenUnix("unixpacket",&net.UnixAddr{Name:path,Net:"unixpacket"});if e!=nil{t.Fatal(e)}
  done:=make(chan error,1)
  go func(){
   server,err:=listener.AcceptUnix();if err!=nil{done<-err;return};defer server.Close()
   var q [64]byte;n,err:=server.Read(q[:]);if err!=nil{done<-err;return}
   if n!=64 || binary.LittleEndian.Uint64(q[24:])!=7 || binary.LittleEndian.Uint64(q[32:])!=253 {done<-os.ErrInvalid;return}
   size:=256;if oversized{size=300};r:=make([]byte,size)
   binary.LittleEndian.PutUint64(r,1);binary.LittleEndian.PutUint64(r[8:],42);binary.LittleEndian.PutUint64(r[88:],10)
   _,err=server.Write(r);done<-err
  }()
  c,e:=net.DialUnix("unixpacket",nil,&net.UnixAddr{Name:path,Net:"unixpacket"});if e!=nil{t.Fatal(e)}
  r,e:=exchange(c,[8]uint64{1,42,9,7,253,450})
  if oversized {if e==nil{t.Fatal("oversized packet accepted")}} else if e!=nil || ordinary(r,42)!=nil {t.Fatal(r,e)}
  if os.Getuid()!=964 && checkPeer(c,os.Getpid())==nil {t.Fatal("foreign service uid accepted")}
  c.Close();listener.Close();if e:=<-done;e!=nil{t.Fatal(e)}
 }
}

func TestLinuxTargetPermissions(t *testing.T) {
 if os.Getuid()!=0 {t.Skip("root ownership test runs in isolated ARM64 guest")}
 path:=filepath.Join(t.TempDir(),"target.json")
 if e:=os.WriteFile(path,[]byte("{}"),0600);e!=nil{t.Fatal(e)}
 if e:=privateTarget(path);e!=nil{t.Fatal(e)}
 os.Chmod(path,0644);if privateTarget(path)==nil{t.Fatal("public descriptor accepted")}
 os.Chmod(path,0600);if e:=os.Symlink(path,path+".link");e!=nil{t.Fatal(e)}
 if privateTarget(path+".link")==nil{t.Fatal("symlink descriptor accepted")}
}
