//go:build darwin && cgo

package core

/*
#include <libproc.h>
#include <arpa/inet.h>
#include <stdlib.h>

// libproc returns socket ports in network byte order.
static int ownsListener(int pid, int port) {
 int size=proc_pidinfo(pid,PROC_PIDLISTFDS,0,NULL,0);
 if(size<=0)return 0;
 size+=16*sizeof(struct proc_fdinfo);
 struct proc_fdinfo *fds=malloc(size);
 if(!fds)return 0;
 int n=proc_pidinfo(pid,PROC_PIDLISTFDS,0,fds,size);
 int found=0;
 for(int i=0;i<n/(int)sizeof(*fds);i++){
  if(fds[i].proc_fdtype!=PROX_FDTYPE_SOCKET)continue;
  struct socket_fdinfo info;
  if(proc_pidfdinfo(pid,fds[i].proc_fd,PROC_PIDFDSOCKETINFO,&info,sizeof(info))!=sizeof(info))continue;
  if(info.psi.soi_kind!=SOCKINFO_TCP)continue;
  struct tcp_sockinfo *tcp=&info.psi.soi_proto.pri_tcp;
  if(tcp->tcpsi_state==TSI_S_LISTEN && ntohs(tcp->tcpsi_ini.insi_lport)==port){found=1;break;}
 }
 free(fds);
 return found;
}
static int holders(char *name) {
 int pids[16];
 return proc_listpidspath(PROC_ALL_PIDS, 0, name, 0, pids, sizeof(pids));
}
*/
import "C"

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

func LocalTCPListenerPID(port int) int {
	rows, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return 0
	}
	for _, r := range rows {
		pid := r.Proc.P_pid
		if pid > 0 && C.ownsListener(C.int(pid), C.int(port)) != 0 {
			return int(pid)
		}
	}
	return 0
}

func FileHeldByProcess(path string) bool {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	return C.holders(name) > 0
}
