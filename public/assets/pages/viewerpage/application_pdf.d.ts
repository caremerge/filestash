interface Window {
    pdfjsLib: {
        getDocument: (src: string | { url: string, isEvalSupported?: boolean }) => { promise: Promise<any> };
        GlobalWorkerOptions: {
            workerSrc: string;
        };
        // Add other properties and methods of pdfjsLib as needed
    };
    env?: string;
    chrome: object;
}

export default function(any): void;