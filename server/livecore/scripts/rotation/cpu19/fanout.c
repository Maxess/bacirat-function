// Linux-only isolated UDP fanout measurement. No external traffic.
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define N 59
#define ROUNDS 2000
#define CHECK(x) do { if (!(x)) { perror(#x); exit(1); } } while (0)
static uint64_t ns(clockid_t clock) {
    struct timespec t;
    CHECK(clock_gettime(clock, &t) == 0);
    return (uint64_t)t.tv_sec * 1000000000 + t.tv_nsec;
}
static int compare(const void *a, const void *b) {
    uint64_t x = *(const uint64_t *)a, y = *(const uint64_t *)b;
    return (x > y) - (x < y);
}
static int tx, rx[N];
static struct sockaddr_in dst[N];
static unsigned char data[N][1200];
static struct iovec vec[N];
static struct mmsghdr msgs[N];

static void run(int peers, int bytes, int batch, int trial) {
    uint64_t cpu = 0, wall[ROUNDS];
    int calls = 0;
    for (int i = 0; i < peers; ++i) vec[i].iov_len = bytes;
    for (int r = 0; r < ROUNDS; ++r) {
        for (int i = 0; i < peers; ++i) memcpy(data[i], &r, sizeof r);
        uint64_t start = ns(CLOCK_THREAD_CPUTIME_ID), t = ns(CLOCK_MONOTONIC);
        for (int i = 0; i < peers;) {
            int count = peers - i < batch ? peers - i : batch;
            ++calls;
            if (batch == 1) {
                ssize_t n = sendto(tx, data[i], bytes, 0, (void *)&dst[i], sizeof dst[i]);
                if (n < 0 && errno == EINTR) continue;
                CHECK(n == bytes);
                ++i;
            } else {
                int n = sendmmsg(tx, msgs+i, count, 0);
                if (n < 0 && errno == EINTR) continue;
                CHECK(n > 0);
                for (int j = 0; j < n; ++j) CHECK(msgs[i+j].msg_len == (unsigned)bytes);
                i += n; // partial completion: retry only the unsent suffix
            }
        }
        wall[r] = ns(CLOCK_MONOTONIC) - t;
        cpu += ns(CLOCK_THREAD_CPUTIME_ID) - start;
        for (int i = 0; i < peers; ++i) {
            unsigned char buf[1200];
            CHECK(recv(rx[i], buf, sizeof buf, MSG_DONTWAIT|MSG_TRUNC) == bytes);
            CHECK(memcmp(buf, data[i], bytes) == 0);
        }
    }
    qsort(wall, ROUNDS, sizeof *wall, compare);
    printf("%d,%d,%d,%d,%d,%.2f,%.2f,%.2f\n", trial, peers, bytes, batch, calls,
           (double)cpu/(ROUNDS*peers), wall[ROUNDS*95/100]/1000.,wall[ROUNDS*99/100]/1000.);
}
int main(void) {
    tx = socket(AF_INET, SOCK_DGRAM, 0);
    CHECK(tx >= 0);
    for (int i = 0; i < N; ++i) {
        dst[i].sin_family = AF_INET;
        dst[i].sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        rx[i] = socket(AF_INET, SOCK_DGRAM, 0);
        CHECK(rx[i] >= 0);
        socklen_t len = sizeof dst[i];
        CHECK(bind(rx[i], (void *)&dst[i], len) == 0);
        CHECK(getsockname(rx[i], (void *)&dst[i], &len) == 0);
        memset(data[i], i, sizeof data[i]);
        vec[i].iov_base = data[i];
        msgs[i].msg_hdr = (struct msghdr){.msg_name=&dst[i],.msg_namelen=len,.msg_iov=&vec[i],.msg_iovlen=1};
    }
    puts("trial,peers,bytes,batch,calls,cpu_ns_per_packet,p95_us_per_round,p99_us_per_round");
    int sizes[] = {1,8,32,59};
    for (int t = 0; t < 6; ++t)
        for (int p = 29; p <= N; p += 30)
            for (int b = 100; b <= 1200; b += 1100)
                for (int j = 0; j < 4; ++j) run(p,b,sizes[t%2 ? 3-j : j],t);
    return 0;
}
