idf_component_register(SRCS "main.c" "lynk_tuya.c" INCLUDE_DIRS "." REQUIRES esp_wifi esp_netif esp_event esp_timer esp_http_client mqtt nvs_flash json mbedtls lwip)
