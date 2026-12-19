// Feed the production session functions a socket pair and test commands.
#include "../main/lynk_tuya.c"

static void observed(void *unused, int on, bool push)
{
    printf("%s %d\n", push ? "push" : "query", on);
}

int main(int argc, char **argv)
{
    const uint8_t test_key[16] = "0123456789abcdef";
    setbuf(stdout, NULL);
    for (int i = 1; i < argc; ++i) {
        LynkDevice *d = open_session(atoi(argv[i]), test_key, observed, NULL);
        if (!d) return 1;
        char line[16];
        while (fgets(line, sizeof(line), stdin)) {
            bool ok;
            switch (line[0]) {
                case '0':
                case '1': ok = lynk_write(d, line[0] == '1'); break;
                case 'i': {
                    int64_t end = millis() + 10500;
                    do {
                        ok = lynk_service(d);
                        usleep(20000);
                    } while (ok && millis() < end);
                    break;
                }
                case 'q': ok = lynk_query(d); break;
                default: ok = lynk_service(d); break;
            }
            if (!ok) break;
            puts(lynk_busy(d) ? "busy" : "ready");
        }
        lynk_close(d);
        puts("closed");
    }
}
