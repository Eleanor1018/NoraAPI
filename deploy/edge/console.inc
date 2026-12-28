# Include only inside the dedicated TLS server. The browser uses one origin.
location = / { return 302 /admin/; }
location = /admin { return 308 /admin/; }
location ^~ /admin/ {
    client_max_body_size 1m;
    proxy_cache off;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    # Never send operator credentials to the direct administration interface.
    # Overwrite any session header sent by the client.
    proxy_set_header Authorization "";
    proxy_set_header X-Nora-Console-Session $http_authorization;
    proxy_pass http://127.0.0.1:18081/admin/;
}
