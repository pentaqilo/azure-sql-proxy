using Microsoft.Azure.Cosmos;
using System.Net;
using System.Security.Cryptography;

// Offline test only. Pin the temporary HTTPS fixture supplied by the Go test.
var options = new CosmosClientOptions {
    ConnectionMode = ConnectionMode.Gateway,
    WebProxy = new WebProxy("http://127.0.0.1:" + int.Parse(args[0])),
    LimitToEndpoint = true,
    ServerCertificateCustomValidationCallback = (cert, _, _) =>
        cert.GetCertHashString(HashAlgorithmName.SHA256) == args[1]
};
using var client = new CosmosClient(
    "https://sample.documents.azure.com:443/",
    Convert.ToBase64String(new byte[64]), options);
using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(10));
var account = await client.ReadAccountAsync().WaitAsync(timeout.Token);
if (account.Id != "sample") throw new Exception("Unexpected account");
Console.WriteLine("Cosmos Gateway SDK account read OK");
