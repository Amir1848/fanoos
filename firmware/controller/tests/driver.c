// Host-only socket adapter for the same exchange used by the ESP32.
#include "../main/lynk_tuya.c"

int main(int argc, char **argv)
{
    if (argc != 3) return 2;
    const uint8_t test_key[16] = "0123456789abcdef";
    printf("%d\n", exchange(atoi(argv[1]), test_key, atoi(argv[2])));
    return 0;
}
